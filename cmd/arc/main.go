// Command arc runs the development server and build steps for an arc app.
//
// The app's main package must accept three flags: -addr (listen address),
// -dev (Vite dev server origin, passed to arc.WithDevServer), and
// -typegen (write TypeScript types to a path and exit). arc.App.Run provides them.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const usage = `arc: development server and build steps for arc apps

Usage:
  arc dev      [flags]  run Go and Vite on one port with live reload
  arc typegen  [flags]  regenerate arc.gen.ts (-check fails if it is out of date)
  arc build    [flags]  typegen, vite build, typecheck, and CGO_ENABLED=0 go build
  arc doctor   [flags]  check the toolchain and project layout
  arc new      <dir>    create a new arc project

Run "arc <command> -h" for the flags of a command.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "dev":
		err = runDev(ctx, args)
	case "typegen":
		err = runTypegen(ctx, args)
	case "build":
		err = runBuild(ctx, args)
	case "doctor":
		err = runDoctor(ctx, args)
	case "new":
		err = runNew(ctx, args)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "arc: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "arc:", err)
		os.Exit(1)
	}
}

// project locates the parts of an arc app.
type project struct {
	pkg        string
	web        string
	typegenOut string
}

func (p *project) registerFlags(fs *flag.FlagSet) {
	fs.StringVar(&p.pkg, "pkg", ".", "Go main package of the app")
	fs.StringVar(&p.web, "web", "web", "frontend directory that contains package.json and vite.config")
	fs.StringVar(&p.typegenOut, "typegen-out", "", "generated TypeScript file (default <web>/src/arc.gen.ts)")
}

func (p *project) typesPath() string {
	if p.typegenOut != "" {
		return p.typegenOut
	}
	return filepath.Join(p.web, "src", "arc.gen.ts")
}

// nodeBin returns the path of an executable installed in the frontend's node_modules.
func (p *project) nodeBin(name string) (string, error) {
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	path, err := filepath.Abs(filepath.Join(p.web, "node_modules", ".bin", name))
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%s not found: install the frontend dependencies in %s", name, p.web)
	}
	return path, nil
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// buildApp compiles the app's main package to binary.
func buildApp(ctx context.Context, pkg, binary string, env ...string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-o", binary, pkg)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s failed:\n%s", pkg, bytes.TrimSpace(out))
	}
	return nil
}

// buildHostApp compiles the app for the machine arc runs on, so that arc can
// execute it even when GOOS or GOARCH select another target.
func buildHostApp(ctx context.Context, pkg, binary string) error {
	out, err := exec.CommandContext(ctx, "go", "env", "GOHOSTOS", "GOHOSTARCH").Output()
	if err != nil {
		return fmt.Errorf("go env GOHOSTOS GOHOSTARCH: %w", err)
	}
	host := strings.Fields(string(out))
	if len(host) != 2 {
		return fmt.Errorf("unexpected go env output %q", out)
	}
	return buildApp(ctx, pkg, binary, "GOOS="+host[0], "GOARCH="+host[1])
}

// generateTypes runs a built app with -typegen and returns the generated file.
func generateTypes(ctx context.Context, binary string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "arc-typegen-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "arc.gen.ts")
	if out, err := exec.CommandContext(ctx, binary, "-typegen", path).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("typegen failed (does the app support -typegen <path>?):\n%s", bytes.TrimSpace(out))
	}
	return os.ReadFile(path)
}

// writeIfChanged writes data to path only when the content differs, so that
// Vite does not reload for an unchanged file. It reports whether it wrote.
func writeIfChanged(path string, data []byte) (bool, error) {
	current, err := os.ReadFile(path)
	if err == nil && bytes.Equal(current, data) {
		return false, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, data, 0o644)
}

// buildTypes compiles the app into a temporary directory and returns its generated types.
func buildTypes(ctx context.Context, p project) ([]byte, error) {
	dir, err := os.MkdirTemp("", "arc-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, exeName("app"))
	if err := buildHostApp(ctx, p.pkg, binary); err != nil {
		return nil, err
	}
	return generateTypes(ctx, binary)
}
