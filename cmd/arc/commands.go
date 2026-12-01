package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func runTypegen(ctx context.Context, args []string) error {
	var p project
	fs := flag.NewFlagSet("arc typegen", flag.ContinueOnError)
	p.registerFlags(fs)
	check := fs.Bool("check", false, "fail if the generated file is out of date instead of writing it")
	if err := fs.Parse(args); err != nil {
		return err
	}

	types, err := buildTypes(ctx, p)
	if err != nil {
		return err
	}
	path := p.typesPath()
	if *check {
		current, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(current, types) {
			return fmt.Errorf("%s is out of date: run arc typegen", path)
		}
		fmt.Printf("%s is up to date\n", path)
		return nil
	}
	wrote, err := writeIfChanged(path, types)
	if err != nil {
		return err
	}
	if wrote {
		fmt.Printf("wrote %s\n", path)
	} else {
		fmt.Printf("%s is up to date\n", path)
	}
	return nil
}

func runBuild(ctx context.Context, args []string) error {
	var p project
	fs := flag.NewFlagSet("arc build", flag.ContinueOnError)
	p.registerFlags(fs)
	output := fs.String("o", "", "output binary (default bin/<package directory name>)")
	// GOOS=linux go tool arc build would build the arc tool itself for Linux,
	// so the target is set with flags instead.
	goos := fs.String("goos", "", "target operating system of the final binary (default: $GOOS or this machine)")
	goarch := fs.String("goarch", "", "target architecture of the final binary (default: $GOARCH or this machine)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	target := []string{"CGO_ENABLED=0"}
	if *goos != "" {
		target = append(target, "GOOS="+*goos)
	}
	if *goarch != "" {
		target = append(target, "GOARCH="+*goarch)
	}
	if *output == "" {
		abs, err := filepath.Abs(p.pkg)
		if err != nil {
			return err
		}
		*output = filepath.Join("bin", filepath.Base(abs))
		if *goos == "windows" || (*goos == "" && runtime.GOOS == "windows") {
			*output += ".exe"
		}
	}

	types, err := buildTypes(ctx, p)
	if err != nil {
		return err
	}
	if _, err := writeIfChanged(p.typesPath(), types); err != nil {
		return err
	}

	vite, err := p.nodeBin("vite")
	if err != nil {
		return err
	}
	// vite build empties its output directory. Restore the placeholder that
	// lets //go:embed compile in a fresh checkout, if the project has one.
	gitkeep := filepath.Join(p.web, "dist", ".gitkeep")
	_, statErr := os.Stat(gitkeep)
	hadGitkeep := statErr == nil
	// Types are already generated; arcVite must not run typegen again, because
	// `go run` would build for GOOS/GOARCH and fail when cross-compiling.
	if err := runIn(ctx, p.web, []string{"ARC_SKIP_TYPEGEN=1"}, vite, "build"); err != nil {
		return err
	}
	if hadGitkeep {
		if err := os.WriteFile(gitkeep, nil, 0o644); err != nil {
			return err
		}
	}

	if err := fileExists(filepath.Join(p.web, "tsconfig.json")); err == nil {
		tsc, err := p.nodeBin("tsc")
		if err != nil {
			return err
		}
		if err := runIn(ctx, p.web, nil, tsc, "--noEmit"); err != nil {
			return err
		}
	} else {
		fmt.Printf("skipped typecheck: %s has no tsconfig.json\n", p.web)
	}

	if err := buildApp(ctx, p.pkg, *output, target...); err != nil {
		return err
	}
	fmt.Printf("built %s\n", *output)
	return nil
}

func runIn(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s in %s: %w", filepath.Base(name), strings.Join(args, " "), dir, err)
	}
	return nil
}

const minGoMinor = 27

func runDoctor(ctx context.Context, args []string) error {
	var p project
	fs := flag.NewFlagSet("arc doctor", flag.ContinueOnError)
	p.registerFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}

	failed := 0
	report := func(name string, err error) {
		if err != nil {
			failed++
			fmt.Printf("FAIL  %s: %v\n", name, err)
			return
		}
		fmt.Printf("ok    %s\n", name)
	}

	report("Go 1.27 or newer", checkGoVersion(ctx))
	report("frontend package.json", fileExists(filepath.Join(p.web, "package.json")))
	_, err := p.nodeBin("vite")
	report("vite installed", err)
	report("dist directory for //go:embed", fileExists(filepath.Join(p.web, "dist")))

	types, err := buildTypes(ctx, p)
	report("app builds and supports -typegen", err)
	if err == nil {
		current, readErr := os.ReadFile(p.typesPath())
		if readErr != nil || !bytes.Equal(current, types) {
			err = fmt.Errorf("%s is out of date: run arc typegen", p.typesPath())
		}
		report("generated types are up to date", err)

		// A route that always redirects needs no component, so a mismatch is a warning.
		keys, file, findErr := findDefineRoutes(filepath.Join(p.web, "src"))
		switch {
		case findErr != nil:
			fmt.Printf("warn  defineRoutes matches Go routes: %v\n", findErr)
		case checkRouteParity(goRouteIDs(types), keys) != nil:
			fmt.Printf("warn  defineRoutes in %s: %v (fine for routes that always redirect)\n", file, checkRouteParity(goRouteIDs(types), keys))
		default:
			fmt.Printf("ok    defineRoutes in %s matches Go routes\n", file)
		}
	}

	if failed > 0 {
		return fmt.Errorf("%d check(s) failed", failed)
	}
	return nil
}

func fileExists(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("%s does not exist", path)
	}
	return nil
}

func checkGoVersion(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "go", "env", "GOVERSION").Output()
	if err != nil {
		return fmt.Errorf("go env GOVERSION: %w", err)
	}
	version := strings.TrimSpace(string(out))
	minor, ok := goMinorVersion(version)
	if !ok {
		return fmt.Errorf("cannot parse Go version %q", version)
	}
	if minor < minGoMinor {
		return errors.New(version + " is too old")
	}
	return nil
}

// goMinorVersion returns 27 for "go1.27.4" or "go1.27rc1".
func goMinorVersion(version string) (int, bool) {
	rest, ok := strings.CutPrefix(version, "go1.")
	if !ok {
		return 0, false
	}
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	minor, err := strconv.Atoi(rest[:end])
	return minor, err == nil
}
