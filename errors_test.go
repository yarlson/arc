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
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		w.SetHeader("X-Layout", "root")
		return rootData{User: "Yaroslav"}, nil
	}, arc.Meta(func(d rootData) arc.Head {
		return arc.Head{Title: "My Site"}
	}))

	arc.Page(app, "/posts/{id}", "post", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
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
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	})
	arc.Page(app, "/boom", "boom", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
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
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	})
	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))
	arc.NotFoundPage(app, "notFound", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		return map[string]string{"path": r.URL.Path}, nil
	}, arc.Parent(root))
	arc.Action(app, "ping", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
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

	// 6. HEAD on 405 writes no body bytes
	headRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(headRec, httptest.NewRequest("HEAD", "http://example.com/_arc/action/ping", nil))
	if headRec.Code != http.StatusMethodNotAllowed || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD 405: expected 405 with empty body, got %d body=%q", headRec.Code, headRec.Body.String())
	}
}

func TestFailedParentCancelsChildAsyncAndExcludesFailedLayoutKey(t *testing.T) {
	childCanceled := make(chan struct{})
	app := arc.New(arc.WithEntry("/assets/main.js"), arc.WithLogger(slog.New(slog.DiscardHandler)))

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"banner": arc.Async(ctx, func(ctx context.Context) (string, error) {
				return "parent-banner", nil
			}),
		}, nil
	})
	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		if r.PathValue("id") == "forbidden" {
			return struct{}{}, arc.Forbidden("no access")
		}
		return struct{}{}, nil
	}, arc.Parent(root))
	arc.Page(app, "/projects/{id}/secret", "secret", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"secret": arc.Async(ctx, func(ctx context.Context) (string, error) {
				<-ctx.Done()
				close(childCanceled)
				return "TOP-SECRET-VALUE", nil
			}),
		}, nil
	}, arc.Parent(proj))

	req := httptest.NewRequest("GET", "http://example.com/projects/forbidden/secret", nil)
	req.Header.Set("Accept", "application/x-ndjson")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	<-childCanceled
	body := rec.Body.String()
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, body)
	}
	if strings.Contains(body, "TOP-SECRET-VALUE") {
		t.Fatalf("descendant async secret leaked into 403 response:\n%s", body)
	}
	if !strings.Contains(body, `"parent-banner"`) {
		t.Fatalf("succeeded parent async should still stream:\n%s", body)
	}
	// Failed layout "project" must NOT be in layoutKeys, while succeeded "root" is.
	lines := strings.Split(strings.TrimSpace(body), "\n")
	var errFrame struct {
		LayoutKeys map[string]string `json:"layoutKeys"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &errFrame); err != nil {
		t.Fatalf("invalid error frame: %v", err)
	}
	if _, hasProj := errFrame.LayoutKeys["project"]; hasProj {
		t.Fatalf("failed layout must be omitted from layoutKeys: %+v", errFrame.LayoutKeys)
	}
	if _, hasRoot := errFrame.LayoutKeys["root"]; !hasRoot {
		t.Fatalf("succeeded parent layout missing from layoutKeys: %+v", errFrame.LayoutKeys)
	}
}

func TestErrorClampingAndActionRevalidationStatusError(t *testing.T) {
	if se := arc.Error(200, "").(*arc.StatusError); se.Status != http.StatusInternalServerError || se.Message != "Internal Server Error" {
		t.Fatalf("expected clamping to 500 with default text, got %+v", se)
	}

	deleted := false
	app := arc.New()
	arc.Page(app, "/items/{id}", "item", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		if deleted {
			return struct{}{}, arc.NotFound("item deleted")
		}
		return struct{}{}, nil
	})
	arc.Action(app, "items.delete", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		deleted = true
		return struct{}{}, nil
	})

	req := httptest.NewRequest("POST", "http://example.com/_arc/action/items.delete", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Arc-Route", "/items/1")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], `"status":404`) || !strings.Contains(lines[1], `"item deleted"`) {
		t.Fatalf("expected 404 error frame on revalidation after delete, got:\n%s", rec.Body.String())
	}
}

func TestUnauthorizedEmits401HTMLAndNDJSONWithDefaultMessage(t *testing.T) {
	if se := arc.Unauthorized("").(*arc.StatusError); se.Status != http.StatusUnauthorized || se.Message != "Unauthorized" {
		t.Fatalf("expected 401 with default Unauthorized message, got %+v", se)
	}

	app := arc.New(arc.WithEntry("/assets/main.js"))
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{User: "Guest"}, nil
	})
	arc.Page(app, "/account", "account", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, arc.Unauthorized("sign in required")
	}, arc.Parent(root))

	htmlRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(htmlRec, httptest.NewRequest("GET", "http://example.com/account", nil))
	if htmlRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 HTML, got %d", htmlRec.Code)
	}
	if !strings.Contains(htmlRec.Body.String(), `"status":401`) || !strings.Contains(htmlRec.Body.String(), `"message":"sign in required"`) {
		t.Fatalf("unexpected 401 HTML shell:\n%s", htmlRec.Body.String())
	}

	ndReq := httptest.NewRequest("GET", "http://example.com/account", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	if ndRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 NDJSON, got %d", ndRec.Code)
	}
	if !strings.Contains(ndRec.Body.String(), `"kind":"error"`) || !strings.Contains(ndRec.Body.String(), `"status":401`) || !strings.Contains(ndRec.Body.String(), `"sign in required"`) {
		t.Fatalf("unexpected 401 NDJSON frame:\n%s", ndRec.Body.String())
	}
}
