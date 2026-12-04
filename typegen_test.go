package arc_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

type treeNode struct {
	Label    string     `json:"label"`
	Secret   string     `json:"-"`
	Children []treeNode `json:"children,omitempty"`
}

type tgStats struct {
	Completed int `json:"completed"`
}

type embeddedBase struct {
	ID string `json:"id"`
}

type tgPageData struct {
	embeddedBase
	FirstName string              `json:"first-name"`
	Raw       []byte              `json:"raw"`
	Note      *string             `json:"note,omitempty"`
	UpdatedAt time.Time           `json:"updatedAt"`
	Tree      treeNode            `json:"tree"`
	Stats     arc.Defer[tgStats]  `json:"stats"`
}

func TestWriteTypesEmitsRoutesActionsDeferAndRecursiveStructs(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/tg", "tg", func(ctx context.Context, w *arc.Responder, r *http.Request) (tgPageData, error) {
		return tgPageData{}, nil
	})
	arc.Action(app, "tg.save", func(ctx context.Context, w *arc.Responder, r *http.Request, in createTaskIn) (createTaskOut, error) {
		return createTaskOut{}, nil
	})

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatalf("WriteTypes failed: %v", err)
	}
	got := buf.String()

	checks := []string{
		"export interface treeNode {",
		"children?: treeNode[];",
		"export interface tgStats {",
		"completed: number;",
		"id: string;",
		`"first-name": string;`,
		"raw: string;",
		"note?: string | null;",
		"updatedAt: string;",
		"stats: Promise<tgStats>;",
		`"tg": tgPageData;`,
		`"tg.save": { input: createTaskIn; output: createTaskOut };`,
	}
	for _, want := range checks {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Secret") {
		t.Errorf("json:\"-\" field leaked into generated types:\n%s", got)
	}
}

func TestWriteTypesEmitsRouteParamsAndPagePaths(t *testing.T) {
	app := arc.New()
	noData := func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) { return struct{}{}, nil }
	root := arc.Layout(app, "/", "root", noData)
	arc.Page(app, "/{$}", "home", noData, arc.Parent(root))
	proj := arc.Layout(app, "/projects/{id}", "project", noData, arc.Parent(root))
	arc.Page(app, "/projects/{id}/tasks", "tasks", noData, arc.Parent(proj))
	arc.Page(app, "/files/{path...}", "file", noData, arc.Parent(root))
	arc.Page(app, "/docs/", "docs", noData, arc.Parent(root))

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatalf("WriteTypes failed: %v", err)
	}
	got := buf.String()

	for _, want := range []string{
		`"root": Record<string, never>;`,
		`"project": { id: string };`,
		`"tasks": { id: string };`,
		`"file": { path: string };`,
		"export type ArcPath = `/` | `/projects/${string}/tasks` | `/files/${string}` | `/docs/${string}`;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
}

type ArcPath struct {
	Segments []string `json:"segments"`
}

func TestWriteTypesRenamesGoTypesThatCollideWithFrameworkNames(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/p", "p", func(ctx context.Context, w *arc.Responder, r *http.Request) (ArcPath, error) {
		return ArcPath{}, nil
	})
	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	for _, want := range []string{"export interface ArcPath2 {", `"p": ArcPath2;`, "export type ArcPath = `/p`;"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
	if strings.Contains(got, "export interface ArcPath {") {
		t.Errorf("Go type ArcPath was emitted under the framework name:\n%s", got)
	}
}

type ArcPath2 struct {
	Count int `json:"count"`
}

func TestWriteTypesGivesEveryGoTypeItsOwnName(t *testing.T) {
	for _, order := range [][2]string{{"a", "b"}, {"b", "a"}} {
		app := arc.New()
		for _, id := range order {
			if id == "a" {
				arc.Page(app, "/a", "a", func(ctx context.Context, w *arc.Responder, r *http.Request) (ArcPath, error) { return ArcPath{}, nil })
			} else {
				arc.Page(app, "/b", "b", func(ctx context.Context, w *arc.Responder, r *http.Request) (ArcPath2, error) { return ArcPath2{}, nil })
			}
		}
		var buf bytes.Buffer
		if err := app.WriteTypes(&buf); err != nil {
			t.Fatal(err)
		}
		got := buf.String()
		declared := map[string]int{}
		for line := range strings.SplitSeq(got, "\n") {
			if name, ok := strings.CutPrefix(line, "export interface "); ok {
				declared[strings.TrimSuffix(name, " {")]++
			}
		}
		for name, n := range declared {
			if n > 1 {
				t.Errorf("order %v: %s declared %d times:\n%s", order, name, n, got)
			}
		}
		if declared["ArcPath"] != 0 {
			t.Errorf("order %v: a Go type took the framework name ArcPath:\n%s", order, got)
		}
	}
}

func TestWriteTypesMapsMultipartFileHeadersToFileTypes(t *testing.T) {
	type uploadInput struct {
		Avatar      *multipart.FileHeader   `json:"avatar"`
		Attachments []*multipart.FileHeader `json:"attachments"`
	}
	app := arc.New()
	arc.Action(app, "files.upload", func(ctx context.Context, w *arc.Responder, r *http.Request, in uploadInput) (struct{}, error) {
		return struct{}{}, nil
	})

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	for _, want := range []string{
		"avatar: File | null;",
		"attachments: File[];",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
}
