package arc_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yarlson/arc"
)

func TestWithAssetsResolvesViteManifestAndServesImmutableAssets(t *testing.T) {
	fsys := fstest.MapFS{
		".vite/manifest.json": &fstest.MapFile{
			Data: []byte(`{
				"src/main.tsx": {
					"file": "assets/main-abc123.js",
					"css": ["assets/main-xyz789.css"],
					"isEntry": true
				}
			}`),
		},
		"assets/main-abc123.js":  &fstest.MapFile{Data: []byte(`console.log("ok")`)},
		"assets/main-xyz789.css": &fstest.MapFile{Data: []byte(`body{margin:0}`)},
		"secret.txt":             &fstest.MapFile{Data: []byte(`do not expose`)},
	}

	app := arc.New(arc.WithAssets(fsys))
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})

	// 1. HTML includes hashed JS & CSS from manifest
	req := httptest.NewRequest("GET", "http://example.com/", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	html := rec.Body.String()
	if !strings.Contains(html, `src="/assets/main-abc123.js"`) || !strings.Contains(html, `href="/assets/main-xyz789.css"`) {
		t.Fatalf("manifest assets missing in HTML:\n%s", html)
	}

	// 2. Asset endpoint sets immutable cache header
	assetReq := httptest.NewRequest("GET", "http://example.com/assets/main-abc123.js", nil)
	assetRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(assetRec, assetReq)
	if assetRec.Code != http.StatusOK || !strings.Contains(assetRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unexpected asset response: code=%d cache=%q", assetRec.Code, assetRec.Header().Get("Cache-Control"))
	}

	// 3. Path traversal outside /assets/ cannot read secret.txt
	travReq := httptest.NewRequest("GET", "http://example.com/assets/../secret.txt", nil)
	travRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(travRec, travReq)
	if strings.Contains(travRec.Body.String(), "do not expose") {
		t.Fatalf("path traversal exposed secret.txt!")
	}

	// 4. Missing asset & directory listing return 404 without immutable Cache-Control
	for _, p := range []string{"/assets/", "/assets/missing.js"} {
		r := httptest.NewRequest("GET", "http://example.com"+p, nil)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s, got %d", p, rec.Code)
		}
		if strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("immutable Cache-Control must not be set on 404 for %s", p)
		}
	}
}

func TestWithDevServerInjectsViteClientHMR(t *testing.T) {
	app := arc.New(arc.WithDevServer("http://localhost:5173/", "src/main.tsx"))
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})

	req := httptest.NewRequest("GET", "http://example.com/", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	html := rec.Body.String()
	if !strings.Contains(html, `src="http://localhost:5173/@vite/client"`) || !strings.Contains(html, `src="http://localhost:5173/src/main.tsx"`) {
		t.Fatalf("expected Vite dev HMR scripts in HTML:\n%s", html)
	}
}
