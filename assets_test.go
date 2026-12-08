package arc_test

import (
	"context"
	"io/fs"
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

func TestWithAssetsServesEmbeddedPublicFilesWithETagAndRespectsRoutePrecedence(t *testing.T) {
	fsys := fstest.MapFS{
		".vite/manifest.json": &fstest.MapFile{
			Data: []byte(`{"src/main.tsx":{"file":"assets/main-abc.js","isEntry":true}}`),
		},
		"manifest.json":        &fstest.MapFile{Data: []byte(`{"internal":true}`)},
		"index.html":           &fstest.MapFile{Data: []byte(`<html>vite index</html>`)},
		".gitkeep":             &fstest.MapFile{Data: []byte(``)},
		".secret/token.txt":    &fstest.MapFile{Data: []byte(`secret`)},
		"assets/main-abc.js":   &fstest.MapFile{Data: []byte(`console.log("ok")`)},
		"favicon.ico":          &fstest.MapFile{Data: []byte("ICO-BYTES")},
		"robots.txt":           &fstest.MapFile{Data: []byte("User-agent: *\nAllow: /\n")},
		"sitemap.xml":          &fstest.MapFile{Data: []byte("<static-sitemap/>")},
		"images/og.png":        &fstest.MapFile{Data: []byte("PNG-BYTES")},
		"images/.hidden.png":   &fstest.MapFile{Data: []byte("HIDDEN")},
		"override-page.txt":    &fstest.MapFile{Data: []byte("STATIC-PAGE")},
	}

	app := arc.New(arc.WithAssets(fsys))
	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	arc.Page(app, "/override-page.txt", "override", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		return map[string]string{"from": "arc-page"}, nil
	})
	app.Handle("GET /sitemap.xml", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<dynamic-sitemap/>"))
	}))
	arc.NotFoundPage(app, "notFound", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		return map[string]string{"missing": r.URL.Path}, nil
	})

	// 1. Public root & nested files return 200 with ETag, must-revalidate (never immutable), and 304 on If-None-Match.
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/favicon.ico", "ICO-BYTES"},
		{"/robots.txt", "User-agent: *\nAllow: /\n"},
		{"/images/og.png", "PNG-BYTES"},
	} {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com"+tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: expected 200, got %d", tc.path, rec.Code)
		}
		if rec.Body.String() != tc.body {
			t.Fatalf("GET %s: expected body %q, got %q", tc.path, tc.body, rec.Body.String())
		}
		cc := rec.Header().Get("Cache-Control")
		if cc != "public, max-age=0, must-revalidate" || strings.Contains(cc, "immutable") {
			t.Fatalf("GET %s: unexpected Cache-Control %q", tc.path, cc)
		}
		etag := rec.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("GET %s: missing ETag", tc.path)
		}

		// Conditional GET with matching ETag returns 304 Not Modified with empty body.
		condReq := httptest.NewRequest("GET", "http://example.com"+tc.path, nil)
		condReq.Header.Set("If-None-Match", etag)
		condRec := httptest.NewRecorder()
		app.Handler().ServeHTTP(condRec, condReq)
		if condRec.Code != http.StatusNotModified || condRec.Body.Len() != 0 {
			t.Fatalf("GET %s If-None-Match: expected 304 empty body, got %d body=%q", tc.path, condRec.Code, condRec.Body.String())
		}

		// HEAD returns 200 with ETag and empty body.
		headRec := httptest.NewRecorder()
		app.Handler().ServeHTTP(headRec, httptest.NewRequest("HEAD", "http://example.com"+tc.path, nil))
		if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 || headRec.Header().Get("ETag") != etag {
			t.Fatalf("HEAD %s: expected 200 empty body with ETag, got %d len=%d etag=%q", tc.path, headRec.Code, headRec.Body.Len(), headRec.Header().Get("ETag"))
		}
	}

	// 2. Explicit app.Handle and arc.Page routes ALWAYS take precedence over embedded public files.
	smRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(smRec, httptest.NewRequest("GET", "http://example.com/sitemap.xml", nil))
	if smRec.Code != http.StatusOK || smRec.Body.String() != "<dynamic-sitemap/>" {
		t.Fatalf("app.Handle must shadow public file: code=%d body=%q", smRec.Code, smRec.Body.String())
	}

	pgRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(pgRec, httptest.NewRequest("GET", "http://example.com/override-page.txt", nil))
	if pgRec.Code != http.StatusOK || !strings.Contains(pgRec.Body.String(), `"from":"arc-page"`) {
		t.Fatalf("arc.Page must shadow public file: code=%d body=%s", pgRec.Code, pgRec.Body.String())
	}

	// 3. Internal/sensitive/dot/index/directory paths are never exposed and return 404 (notFound) without immutable.
	for _, blocked := range []string{
		"/.vite/manifest.json",
		"/manifest.json",
		"/index.html",
		"/.gitkeep",
		"/.secret/token.txt",
		"/images/.hidden.png",
		"/images/",
		"/images",
		"/does-not-exist",
	} {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com"+blocked, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: expected 404, got %d (body=%q)", blocked, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("GET %s: must never set immutable Cache-Control on 404", blocked)
		}
		if !strings.Contains(rec.Body.String(), `"chain":["notFound"]`) {
			t.Fatalf("GET %s: expected NotFoundPage fallback, got %s", blocked, rec.Body.String())
		}
	}
}

func TestWithAssetsPublicFilesSecurityAndEdgeCases(t *testing.T) {
	fsys := fstest.MapFS{
		".vite/manifest.json": &fstest.MapFile{
			Data: []byte(`{"src/main.tsx":{"file":"assets/main-abc.js","isEntry":true}}`),
		},
		"assets/main-abc.js": &fstest.MapFile{Data: []byte(`console.log("ok")`)},
		"images/og.png":      &fstest.MapFile{Data: []byte("STATIC-OG")},
		"webhook":            &fstest.MapFile{Data: []byte("STATIC-WEBHOOK")},
		"favicon.ico":        &fstest.MapFile{Data: []byte("ICO")},
		"link.txt":           &fstest.MapFile{Data: []byte("SYMLINK"), Mode: fs.ModeSymlink | 0o777},
	}

	app := arc.New(arc.WithAssets(fsys))
	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	app.Handle("GET /images/og.png", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	app.Handle("POST /webhook", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))

	// 1. Encoded slash (%2F) must NOT bypass explicit route precedence on /images/og.png.
	encRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(encRec, httptest.NewRequest("GET", "http://example.com/images%2Fog.png", nil))
	if encRec.Code != http.StatusNotFound || strings.Contains(encRec.Body.String(), "STATIC-OG") {
		t.Fatalf("encoded slash bypassed route precedence: code=%d body=%q", encRec.Code, encRec.Body.String())
	}

	// 2. Symlink entry is excluded from public files.
	symRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(symRec, httptest.NewRequest("GET", "http://example.com/link.txt", nil))
	if symRec.Code != http.StatusNotFound {
		t.Fatalf("symlink must not be served: code=%d", symRec.Code)
	}

	// 3. GET on POST-only route preserves 405 Method Not Allowed instead of serving public file.
	mRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(mRec, httptest.NewRequest("GET", "http://example.com/webhook", nil))
	if mRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 Method Not Allowed, got %d body=%q", mRec.Code, mRec.Body.String())
	}

	// 4. Public files work even without NotFoundPage registered, while unknown paths return standard 404.
	favRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(favRec, httptest.NewRequest("GET", "http://example.com/favicon.ico", nil))
	if favRec.Code != http.StatusOK || favRec.Body.String() != "ICO" {
		t.Fatalf("expected 200 ICO without NotFoundPage, got %d %q", favRec.Code, favRec.Body.String())
	}
	missRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(missRec, httptest.NewRequest("GET", "http://example.com/missing", nil))
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("expected standard 404, got %d", missRec.Code)
	}
}
