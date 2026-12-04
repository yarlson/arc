package arc_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

func TestCacheControlChainMergingVaryAndCookieDowngrade(t *testing.T) {
	app := arc.New(arc.WithLogger(slog.New(slog.DiscardHandler)))

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Cache(arc.CacheControl{
		Public:               true,
		MaxAge:               5 * time.Minute,
		SMaxAge:              10 * time.Minute,
		StaleWhileRevalidate: 2 * time.Minute,
	}))

	// 1. Leaf narrows MaxAge/SMaxAge/SWR -> minimum wins, Vary includes Accept & X-Arc-Loaded.
	arc.Page(app, "/public", "public", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCacheControl(arc.CacheControl{
			Public:               true,
			MaxAge:               30 * time.Second,
			SMaxAge:              60 * time.Second,
			StaleWhileRevalidate: 15 * time.Second,
		})
		return struct{}{}, nil
	}, arc.Parent(root))

	// 2. Leaf sets a cookie -> downgrades public to private and drops s-maxage.
	arc.Page(app, "/with-cookie", "withCookie", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCookie(&http.Cookie{Name: "sid", Value: "123", Path: "/"})
		w.SetCacheControl(arc.CacheControl{
			Public:  true,
			MaxAge:  60 * time.Second,
			SMaxAge: 120 * time.Second,
		})
		return struct{}{}, nil
	}, arc.Parent(root))

	// 3. Leaf sets NoStore -> wins for entire response; Vary is not unnecessarily added.
	arc.Page(app, "/nostore", "nostore", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCacheControl(arc.CacheControl{NoStore: true})
		return struct{}{}, nil
	}, arc.Parent(root))

	// 4. Leaf returns unexpected 500 -> NO Cache-Control emitted.
	arc.Page(app, "/boom", "boom", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, errors.New("db failed")
	}, arc.Parent(root))

	// 5. Private parent layout + public child -> private wins even when parent is skipped via X-Arc-Loaded!
	privLayout := arc.Layout(app, "/priv", "privLayout", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Cache(arc.CacheControl{Private: true, MaxAge: 20 * time.Second}))
	arc.Page(app, "/priv/page", "privPage", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCacheControl(arc.CacheControl{Public: true, MaxAge: 120 * time.Second})
		return struct{}{}, nil
	}, arc.Parent(privLayout))

	// Check /public (HTML and NDJSON)
	for _, accept := range []string{"text/html", "application/x-ndjson"} {
		req := httptest.NewRequest("GET", "http://example.com/public", nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)

		wantCC := "public, max-age=30, s-maxage=60, stale-while-revalidate=15"
		if got := rec.Header().Get("Cache-Control"); got != wantCC {
			t.Errorf("%s /public Cache-Control = %q, want %q", accept, got, wantCC)
		}
		vary := rec.Header().Get("Vary")
		if !strings.Contains(vary, "Accept") || !strings.Contains(vary, "X-Arc-Loaded") {
			t.Errorf("%s /public Vary = %q, want Accept and X-Arc-Loaded", accept, vary)
		}
	}

	// Check /with-cookie -> downgraded to private without s-maxage
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/with-cookie", nil))
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=60, stale-while-revalidate=120" {
		t.Fatalf("/with-cookie Cache-Control = %q", got)
	}
	if strings.Contains(rec.Header().Get("Cache-Control"), "public") || strings.Contains(rec.Header().Get("Cache-Control"), "s-maxage") {
		t.Fatalf("/with-cookie must never be public or have s-maxage: %q", rec.Header().Get("Cache-Control"))
	}

	// Check /nostore -> no-store wins and Vary is not added
	nsRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(nsRec, httptest.NewRequest("GET", "http://example.com/nostore", nil))
	if got := nsRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("/nostore Cache-Control = %q, want no-store", got)
	}
	if got := nsRec.Header().Get("Vary"); got != "" {
		t.Fatalf("/nostore Vary = %q, want empty", got)
	}

	// Check /boom -> 500 never emits Cache-Control
	boomRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(boomRec, httptest.NewRequest("GET", "http://example.com/boom", nil))
	if boomRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", boomRec.Code)
	}
	if got := boomRec.Header().Get("Cache-Control"); got != "" {
		t.Fatalf("500 response must not emit Cache-Control, got %q", got)
	}

	// Check /priv/page with skipped layouts -> still private, max-age=20
	privReq := httptest.NewRequest("GET", "http://example.com/priv/page", nil)
	privReq.Header.Set("Accept", "application/x-ndjson")
	privReq.Header.Set("X-Arc-Loaded", "root,privLayout")
	privRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(privRec, privReq)
	if got := privRec.Header().Get("Cache-Control"); got != "private, max-age=20, stale-while-revalidate=120" {
		t.Fatalf("/priv/page Cache-Control = %q, want private, max-age=20, stale-while-revalidate=120", got)
	}
}

func TestCacheControlPreservesMultiVaryAndNeverCachesNotFoundPage(t *testing.T) {
	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.AddHeader("Vary", "Accept-Encoding")
		w.AddHeader("Vary", "Accept-Language")
		return struct{}{}, nil
	}, arc.Cache(arc.CacheControl{Public: true, MaxAge: 60 * time.Second}))

	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCacheControl(arc.CacheControl{Public: true, NoCache: true, MaxAge: 30 * time.Second})
		return struct{}{}, nil
	}, arc.Parent(root))

	arc.NotFoundPage(app, "notFound", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))

	// 1. Multi-entry Vary headers are ALL preserved alongside Accept & X-Arc-Loaded.
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/", nil))
	if got := rec.Header().Get("Cache-Control"); got != "public, no-cache, max-age=30" {
		t.Fatalf("Cache-Control = %q, want public, no-cache, max-age=30", got)
	}
	vary := rec.Header().Get("Vary")
	for _, tok := range []string{"Accept-Encoding", "Accept-Language", "Accept", "X-Arc-Loaded"} {
		if !strings.Contains(vary, tok) {
			t.Fatalf("Vary %q missing %q", vary, tok)
		}
	}

	// 2. NotFoundPage (404) must NOT inherit root's public Cache-Control.
	nfRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(nfRec, httptest.NewRequest("GET", "http://example.com/missing", nil))
	if nfRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", nfRec.Code)
	}
	if got := nfRec.Header().Get("Cache-Control"); got != "" {
		t.Fatalf("404 NotFoundPage must not inherit root Cache-Control, got %q", got)
	}
}
