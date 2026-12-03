package arc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yarlson/arc"
)

func TestStatusErrorPreservesParentLayoutInHTMLAndNDJSON(t *testing.T) {
	app := arc.New(arc.WithEntry("/assets/main.js"))
	root := arc.Layout(app, "/", "root", func(ctx context.Context, r *http.Request) (rootData, error) {
		arc.SetHeader(ctx, "X-Layout", "root")
		return rootData{User: "Yaroslav"}, nil
	}, arc.Meta(func(d rootData) arc.Head {
		return arc.Head{Title: "My Site"}
	}))

	arc.Page(app, "/posts/{id}", "post", func(ctx context.Context, r *http.Request) (struct{}, error) {
		if r.PathValue("id") == "secret" {
			return struct{}{}, arc.Forbidden("members only")
		}
		return struct{}{}, arc.NotFound("post not found")
	}, arc.Parent(root))

	// 1. Initial HTML GET -> 404 with HTML shell, parent match, parent head, and error payload.
	htmlRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(htmlRec, httptest.NewRequest("GET", "http://example.com/posts/999", nil))
	if htmlRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", htmlRec.Code)
	}
	if ct := htmlRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("expected text/html, got %q", ct)
	}
	if got := htmlRec.Header().Get("X-Layout"); got != "root" {
		t.Fatalf("expected parent layout header X-Layout=root, got %q", got)
	}
	body := htmlRec.Body.String()
	for _, want := range []string{
		"<title>My Site</title>",
		`"chain":["root","post"]`,
		`"id":"root","data":{"user":"Yaroslav"}`,
		`"status":404`,
		`"message":"post not found"`,
		`"route":"post"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("404 HTML shell missing %q:\n%s", want, body)
		}
	}

	// 2. Soft nav NDJSON -> 403 with error frame and preserved parent matches.
	ndReq := httptest.NewRequest("GET", "http://example.com/posts/secret", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	if ndRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", ndRec.Code)
	}
	if ct := ndRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/x-ndjson") {
		t.Fatalf("expected application/x-ndjson, got %q", ct)
	}
	var frame struct {
		Kind    string   `json:"kind"`
		URL     string   `json:"url"`
		Chain   []string `json:"chain"`
		Matches []struct {
			ID   string   `json:"id"`
			Data rootData `json:"data"`
		} `json:"matches"`
		Error struct {
			Status  int    `json:"status"`
			Message string `json:"message"`
			Route   string `json:"route"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(ndRec.Body.String())), &frame); err != nil {
		t.Fatalf("invalid error NDJSON frame: %v\nbody=%s", err, ndRec.Body.String())
	}
	if frame.Kind != "error" || frame.URL != "/posts/secret" || len(frame.Chain) != 2 || len(frame.Matches) != 1 || frame.Matches[0].Data.User != "Yaroslav" {
		t.Fatalf("unexpected error frame: %+v", frame)
	}
	if frame.Error.Status != 403 || frame.Error.Message != "members only" || frame.Error.Route != "post" {
		t.Fatalf("unexpected error detail: %+v", frame.Error)
	}
}

func TestProductionUnexpected500MountsShellWhenAssetsConfiguredWithoutLeaking(t *testing.T) {
	app := arc.New(
		arc.WithEntry("/assets/main.js"),
		arc.WithLogger(slog.New(slog.DiscardHandler)),
	)
	root := arc.Layout(app, "/", "root", func(ctx context.Context, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	})
	arc.Page(app, "/boom", "boom", func(ctx context.Context, r *http.Request) (struct{}, error) {
		return struct{}{}, errors.New("db password leaked")
	}, arc.Parent(root))

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/boom", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "db password") {
		t.Fatalf("internal error leaked in HTML shell:\n%s", body)
	}
	if !strings.Contains(body, `"message":"loader error"`) || !strings.Contains(body, `"route":"boom"`) {
		t.Fatalf("expected sanitized error payload in HTML shell:\n%s", body)
	}
}

func TestNotFoundPageRenders404InsideLayoutWithoutAffectingAssetsOrMethods(t *testing.T) {
	dist := fstest.MapFS{
		".vite/manifest.json": &fstest.MapFile{
			Data: []byte(`{"src/main.tsx":{"file":"assets/main.js","isEntry":true}}`),
		},
		"assets/main.js": &fstest.MapFile{Data: []byte(`console.log("ok")`)},
	}
	app := arc.New(arc.WithAssets(dist))
	root := arc.Layout(app, "/", "root", func(ctx context.Context, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	})
	arc.Page(app, "/{$}", "home", func(ctx context.Context, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))
	arc.NotFoundPage(app, "notFound", func(ctx context.Context, r *http.Request) (map[string]string, error) {
		return map[string]string{"path": r.URL.Path}, nil
	}, arc.Parent(root))
	arc.Action(app, "ping", func(ctx context.Context, r *http.Request, in struct{}) (struct{}, error) {
		return struct{}{}, nil
	})

	// 1. Unknown GET -> 404 HTML shell mounting root + notFound
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/does-not-exist", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"chain":["root","notFound"]`) || !strings.Contains(body, `"/does-not-exist"`) {
		t.Fatalf("unexpected notFound HTML shell:\n%s", body)
	}

	// 2. Unknown soft nav -> 404 NDJSON init frame
	ndReq := httptest.NewRequest("GET", "http://example.com/nope", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	if ndRec.Code != http.StatusNotFound || !strings.Contains(ndRec.Body.String(), `"chain":["root","notFound"]`) {
		t.Fatalf("unexpected notFound NDJSON: %d %s", ndRec.Code, ndRec.Body.String())
	}

	// 3. Missing asset stays plain 404 without immutable Cache-Control
	assetRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(assetRec, httptest.NewRequest("GET", "http://example.com/assets/missing.js", nil))
	if assetRec.Code != http.StatusNotFound || strings.Contains(assetRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unexpected missing asset response: %d cc=%q", assetRec.Code, assetRec.Header().Get("Cache-Control"))
	}

	// 4. GET on POST-only action returns 405 Method Not Allowed, not NotFoundPage
	methodRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(methodRec, httptest.NewRequest("GET", "http://example.com/_arc/action/ping", nil))
	if methodRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /_arc/action/ping, got %d", methodRec.Code)
	}

	// 5. WriteTypes includes notFound in ArcRoutes and omits empty pattern from ArcPath
	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatal(err)
	}
	ts := buf.String()
	if !strings.Contains(ts, `"notFound":`) {
		t.Fatalf("expected notFound in ArcRoutes:\n%s", ts)
	}
	if !strings.Contains(ts, "export type ArcPath = `/`;") {
		t.Fatalf("expected ArcPath to exclude empty NotFoundPage pattern:\n%s", ts)
	}
}
