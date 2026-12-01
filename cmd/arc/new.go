package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"text/template"
)

// projectTemplate holds the files of a new project. Names end in .tmpl, so that Go
// does not build template/main.go and a dotfile name is not needed.
//
//go:embed template
var projectTemplate embed.FS

// templateNames maps template file names whose output name differs.
var templateNames = map[string]string{"gitignore": ".gitignore"}

func runNew(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("arc new", flag.ContinueOnError)
	module := fs.String("module", "", "Go module path (default: the directory name)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: arc new [-module path] <directory>")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("arc new needs exactly one directory")
	}
	dir := fs.Arg(0)
	name := filepath.Base(filepath.Clean(dir))
	if *module == "" {
		*module = name
	}
	if err := createProject(dir, name, *module); err != nil {
		return err
	}
	fmt.Printf(`created %s

Next steps:
  cd %s
  go get github.com/yarlson/arc@latest
  go get -tool github.com/yarlson/arc/cmd/arc
  (cd web && npm install)
  go tool arc dev
`, dir, dir)
	return nil
}

// createProject writes the project template into dir, which must be missing or empty.
func createProject(dir, name, module string) error {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data := map[string]string{"Name": name, "Module": module}
	err := fs.WalkDir(projectTemplate, "template", func(p string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := projectTemplate.ReadFile(p)
		if err != nil {
			return err
		}
		// [[ ]] delimiters, because JSX uses {{ }}.
		tmpl, err := template.New(p).Delims("[[", "]]").Parse(string(raw))
		if err != nil {
			return err
		}
		var out bytes.Buffer
		if err := tmpl.Execute(&out, data); err != nil {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(p, "template/"), ".tmpl")
		if renamed, ok := templateNames[path.Base(rel)]; ok {
			rel = path.Join(path.Dir(rel), renamed)
		}
		return writeFile(filepath.Join(dir, filepath.FromSlash(rel)), out.Bytes())
	})
	if err != nil {
		return err
	}
	// //go:embed all:web/dist needs the directory before the first vite build.
	return writeFile(filepath.Join(dir, "web", "dist", ".gitkeep"), nil)
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
