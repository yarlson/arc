package arc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/netip"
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

type tgGenericPage[T any] struct {
	Items []T `json:"items"`
}

type tgGenericPair[K, V any] struct {
	Key   K `json:"key"`
	Value V `json:"value"`
}

type tgUUID [16]byte

func (u tgUUID) MarshalText() ([]byte, error) {
	return []byte("00000000-0000-0000-0000-000000000000"), nil
}

type tgPtrText struct {
	raw string
}

func (p *tgPtrText) MarshalText() ([]byte, error) {
	return []byte(p.raw), nil
}

type tgCustomJSON struct {
	Count int `json:"count"`
}

func (c tgCustomJSON) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Count int `json:"count"`
	}{Count: c.Count})
}

func (c tgCustomJSON) MarshalText() ([]byte, error) {
	return []byte("custom"), nil
}

func TestWriteTypesSanitizesGenericStructNames(t *testing.T) {
	type payload struct {
		Single tgGenericPage[tgStats]           `json:"single"`
		Slice  tgGenericPage[[]tgStats]         `json:"slice"`
		Pair   tgGenericPair[string, *tgStats]  `json:"pair"`
	}
	app := arc.New()
	arc.Page(app, "/generics", "generics", func(ctx context.Context, w *arc.Responder, r *http.Request) (payload, error) {
		return payload{}, nil
	})

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatalf("WriteTypes failed: %v", err)
	}
	got := buf.String()

	for _, want := range []string{
		"export interface tgGenericPage_tgStats {",
		"export interface tgGenericPage_tgStats2 {",
		"export interface tgGenericPair_string_tgStats {",
		"single: tgGenericPage_tgStats;",
		"slice: tgGenericPage_tgStats2;",
		"pair: tgGenericPair_string_tgStats;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}

	for line := range strings.SplitSeq(got, "\n") {
		name, ok := strings.CutPrefix(line, "export interface ")
		if !ok {
			continue
		}
		name = strings.TrimSuffix(name, " {")
		if strings.ContainsAny(name, "[].,/* ") {
			t.Errorf("invalid TypeScript interface name %q in:\n%s", name, got)
		}
	}
}

func TestWriteTypesMapsRawMessageAndTextMarshalers(t *testing.T) {
	type Record struct {
		Value string `json:"value"`
	}
	type payload struct {
		Raw        json.RawMessage        `json:"raw"`
		OptRaw     *json.RawMessage       `json:"optRaw,omitempty"`
		Bytes      []byte                 `json:"bytes"`
		Addr       netip.Addr             `json:"addr"`
		ID         tgUUID                 `json:"id"`
		Code       tgPtrText              `json:"code"`
		OptCode    *tgPtrText             `json:"optCode,omitempty"`
		CustomJSON tgCustomJSON           `json:"customJson"`
		At         time.Time              `json:"at"`
		ByAddrPtr  map[*netip.Addr]string `json:"byAddrPtr"`
		Record     Record                 `json:"record"`
	}
	// Confirm Go's encoding/json actually serializes non-pointer tgPtrText as {}
	// while *tgPtrText serializes as a string, matching the emitted TS types.
	samplePtr := tgPtrText{raw: "abc"}
	encoded, err := json.Marshal(payload{Code: tgPtrText{raw: "val"}, OptCode: &samplePtr})
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if !strings.Contains(string(encoded), `"code":{}`) || !strings.Contains(string(encoded), `"optCode":"abc"`) {
		t.Fatalf("unexpected encoding/json behavior for tgPtrText: %s", encoded)
	}

	app := arc.New()
	arc.Page(app, "/special", "special", func(ctx context.Context, w *arc.Responder, r *http.Request) (payload, error) {
		return payload{}, nil
	})

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatalf("WriteTypes failed: %v", err)
	}
	got := buf.String()

	for _, want := range []string{
		"raw: unknown;",
		"optRaw?: unknown | null;",
		"bytes: string;",
		"addr: string;",
		"id: string;",
		"code: tgPtrText;",
		"optCode?: string | null;",
		"customJson: tgCustomJSON;",
		"at: string;",
		"byAddrPtr: Record<string, string>;",
		"export interface Record2 {",
		"record: Record2;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
	if strings.Contains(got, "export interface Record {") {
		t.Errorf("Go struct Record shadowed built-in TS Record:\n%s", got)
	}
}

func TestWriteTypesEmitsArcQueriesAndReservesName(t *testing.T) {
	type ArcQueries struct {
		Count int `json:"count"`
	}
	type searchIn struct {
		Q string `json:"q"`
	}
	type searchOut struct {
		Items []string `json:"items"`
	}
	app := arc.New()
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (ArcQueries, error) {
		return ArcQueries{}, nil
	})
	arc.Query(app, "items.search", func(ctx context.Context, w *arc.Responder, r *http.Request, in searchIn) (searchOut, error) {
		return searchOut{}, nil
	})

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	for _, want := range []string{
		"export interface ArcQueries2 {",
		"export interface ArcQueries {",
		`"items.search": { input: searchIn; output: searchOut };`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
}
