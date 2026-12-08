package arc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

func TestQueryDecodingCachingMiddlewareHooksAndErrors(t *testing.T) {
	type searchIn struct {
		Q      string     `json:"q"`
		Limit  int        `json:"limit"`
		Tags   []string   `json:"tags"`
		Active bool       `json:"active"`
		Cursor *int       `json:"cursor"`
		Addr   netip.Addr `json:"addr"`
	}
	type searchOut struct {
		Q      string   `json:"q"`
		Limit  int      `json:"limit"`
		Tags   []string `json:"tags"`
		Active bool     `json:"active"`
		Cursor *int     `json:"cursor"`
		Addr   string   `json:"addr"`
	}

	var order []string
	var hookEvents []string
	var logs bytes.Buffer
	var afterRan atomic.Bool

	appMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, "app-query")
			next.ServeHTTP(w, r)
		})
	}
	perMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, "per-query")
			next.ServeHTTP(w, r)
		})
	}

	app := arc.New(
		arc.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))),
		arc.WithQueryMiddleware(nil, appMW),
		arc.WithHooks(arc.Hooks{
			OnQuery: func(ctx context.Context, e arc.QueryEvent) (context.Context, func(error)) {
				hookEvents = append(hookEvents, e.Name+":"+e.Path)
				return ctx, func(err error) {
					if err != nil {
						hookEvents = append(hookEvents, "err:"+e.Name)
					} else {
						hookEvents = append(hookEvents, "ok:"+e.Name)
					}
				}
			},
		}),
	)

	arc.Query(app, "users.search", func(ctx context.Context, w *arc.Responder, r *http.Request, in searchIn) (searchOut, error) {
		arc.After(ctx, func(bg context.Context) {
			afterRan.Store(true)
		})
		if in.Q == "missing" {
			return searchOut{}, arc.NotFound("no users")
		}
		if in.Q == "denied" {
			w.SetHeader("WWW-Authenticate", "Bearer")
			return searchOut{}, arc.Unauthorized("login required")
		}
		if in.Q == "invalid" {
			return searchOut{}, arc.ActionFieldErrors("bad filter", map[string]string{"q": "too short"})
		}
		if in.Q == "fail" {
			return searchOut{}, errors.New("secret sql error")
		}
		if in.Q == "panic" {
			panic("secret query panic")
		}
		return searchOut{
			Q:      in.Q,
			Limit:  in.Limit,
			Tags:   in.Tags,
			Active: in.Active,
			Cursor: in.Cursor,
			Addr:   in.Addr.String(),
		}, nil
	}, arc.QueryUse(perMW), arc.QueryCache(arc.CacheControl{Public: true, MaxAge: 30 * time.Second}))

	// 1. Happy path: query param decoding, middleware order, cache headers, Vary: Accept, hooks, arc.After.
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/_arc/query/users.search?q=ada&limit=5&tags=go&tags=react&active=true&cursor=10&addr=192.0.2.1", nil))
	if err := app.Wait(context.Background()); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=30" {
		t.Fatalf("unexpected Cache-Control %q", cc)
	}
	if vary := rec.Header().Get("Vary"); !strings.Contains(vary, "Accept") {
		t.Fatalf("expected Vary: Accept, got %q", vary)
	}
	if strings.Join(order, ",") != "app-query,per-query" {
		t.Fatalf("unexpected middleware order: %v", order)
	}
	if !afterRan.Load() {
		t.Fatal("expected arc.After task to execute after query")
	}
	var okResp struct {
		OK   bool      `json:"ok"`
		Data searchOut `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !okResp.OK || okResp.Data.Q != "ada" || okResp.Data.Limit != 5 || len(okResp.Data.Tags) != 2 || !okResp.Data.Active || okResp.Data.Cursor == nil || *okResp.Data.Cursor != 10 || okResp.Data.Addr != "192.0.2.1" {
		t.Fatalf("unexpected query output: %+v", okResp)
	}
	if strings.Join(hookEvents, ",") != "users.search:/_arc/query/users.search,ok:users.search" {
		t.Fatalf("unexpected hook events: %v", hookEvents)
	}

	// 2. Bad input (bad int or malformed query escape) -> 400 JSON.
	badRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(badRec, httptest.NewRequest("GET", "http://example.com/_arc/query/users.search?limit=notanint", nil))
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), `"invalid query input"`) {
		t.Fatalf("expected 400 invalid query input, got %d: %s", badRec.Code, badRec.Body.String())
	}
	malformedRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(malformedRec, httptest.NewRequest("GET", "http://example.com/_arc/query/users.search?q=%zz", nil))
	if malformedRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed query escape, got %d", malformedRec.Code)
	}

	// 3. StatusError (404 / 401) -> real status, responder headers, NO Cache-Control.
	uRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(uRec, httptest.NewRequest("GET", "http://example.com/_arc/query/users.search?q=denied", nil))
	if uRec.Code != http.StatusUnauthorized || uRec.Header().Get("WWW-Authenticate") != "Bearer" || uRec.Header().Get("Cache-Control") != "" {
		t.Fatalf("unexpected 401 query response: code=%d hdr=%v body=%s", uRec.Code, uRec.Header(), uRec.Body.String())
	}
	if !strings.Contains(uRec.Body.String(), `"login required"`) {
		t.Fatalf("missing message in 401 body: %s", uRec.Body.String())
	}

	// 4. UserError -> 422 with structured fields, NO Cache-Control.
	fRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(fRec, httptest.NewRequest("GET", "http://example.com/_arc/query/users.search?q=invalid", nil))
	if fRec.Code != http.StatusUnprocessableEntity || fRec.Header().Get("Cache-Control") != "" || !strings.Contains(fRec.Body.String(), `"too short"`) {
		t.Fatalf("unexpected 422 query response: code=%d body=%s", fRec.Code, fRec.Body.String())
	}

	// 5. Internal error & panic -> 500 generic "query failed" in prod, logged WITHOUT query string.
	for _, q := range []string{"fail", "panic"} {
		eRec := httptest.NewRecorder()
		app.Handler().ServeHTTP(eRec, httptest.NewRequest("GET", "http://example.com/_arc/query/users.search?q="+q+"&token=leak-me", nil))
		if eRec.Code != http.StatusInternalServerError {
			t.Fatalf("q=%s expected 500, got %d", q, eRec.Code)
		}
		if strings.Contains(eRec.Body.String(), "secret") || !strings.Contains(eRec.Body.String(), `"query failed"`) {
			t.Fatalf("q=%s leaked error or wrong body: %s", q, eRec.Body.String())
		}
		if eRec.Header().Get("Cache-Control") != "" {
			t.Fatalf("q=%s 500 must not emit Cache-Control", q)
		}
	}
	if strings.Contains(logs.String(), "leak-me") {
		t.Fatalf("query failure log leaked query string:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "secret sql error") || !strings.Contains(logs.String(), "secret query panic") {
		t.Fatalf("expected internal errors in server log:\n%s", logs.String())
	}

	// 6. Unknown query -> 404.
	unkRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(unkRec, httptest.NewRequest("GET", "http://example.com/_arc/query/nope", nil))
	if unkRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown query, got %d", unkRec.Code)
	}
}

func TestQueryDevModeDetailsAndManifest(t *testing.T) {
	app := arc.New(
		arc.WithDevServer("http://localhost:5173", "src/main.tsx"),
		arc.WithLogger(slog.New(slog.DiscardHandler)),
	)
	type pingIn struct {
		Name string `json:"name"`
	}
	arc.Query(app, "ping", func(ctx context.Context, w *arc.Responder, r *http.Request, in pingIn) (string, error) {
		return "", errors.New("dev boom")
	})

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/_arc/query/ping?name=a", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"dev boom"`) || !strings.Contains(rec.Body.String(), `"snippet"`) {
		t.Fatalf("expected dev details in 500 query response: %d %s", rec.Code, rec.Body.String())
	}

	mRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(mRec, httptest.NewRequest("GET", "http://example.com/_arc/dev/manifest", nil))
	if !strings.Contains(mRec.Body.String(), `"queries"`) || !strings.Contains(mRec.Body.String(), `"ping"`) {
		t.Fatalf("expected queries in dev manifest:\n%s", mRec.Body.String())
	}
}

func TestScopedRevalidationOptOutRevalidationAndClearClientCache(t *testing.T) {
	var rootCalls, projCalls, tasksCalls atomic.Int32

	requireAuth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Auth") != "ok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		rootCalls.Add(1)
		return map[string]string{"user": "Ada"}, nil
	}, arc.Use(requireAuth), arc.Cache(arc.CacheControl{Private: true, MaxAge: 30 * time.Second}))
	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		projCalls.Add(1)
		return map[string]string{"id": r.PathValue("id")}, nil
	}, arc.Parent(root))
	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		tasksCalls.Add(1)
		w.SetCacheControl(arc.CacheControl{Public: true, MaxAge: 120 * time.Second})
		return map[string]string{"list": "fresh"}, nil
	}, arc.Parent(proj))

	arc.Action(app, "tasks.ping", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (map[string]bool, error) {
		return map[string]bool{"ok": true}, nil
	})
	arc.Action(app, "auth.logout", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		w.ClearClientCache()
		return struct{}{}, nil
	})

	// 1. GET with X-Arc-Only: tasks skips root & project loaders, runs ONLY tasks, preserves parent private cache + Vary: X-Arc-Only.
	req := httptest.NewRequest("GET", "http://example.com/projects/42/tasks", nil)
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("X-Auth", "ok")
	req.Header.Set("X-Arc-Only", "tasks")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rootCalls.Load() != 0 || projCalls.Load() != 0 || tasksCalls.Load() != 1 {
		t.Fatalf("expected only tasks loader to run, got root=%d proj=%d tasks=%d", rootCalls.Load(), projCalls.Load(), tasksCalls.Load())
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "private") || !strings.Contains(rec.Header().Get("Vary"), "X-Arc-Only") {
		t.Fatalf("expected private cache and Vary: X-Arc-Only, got cc=%q vary=%q", rec.Header().Get("Cache-Control"), rec.Header().Get("Vary"))
	}

	// 2. X-Arc-Only still runs parent layout arc.Use auth middleware!
	unauthReq := httptest.NewRequest("GET", "http://example.com/projects/42/tasks", nil)
	unauthReq.Header.Set("Accept", "application/x-ndjson")
	unauthReq.Header.Set("X-Arc-Only", "tasks")
	unauthRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized || tasksCalls.Load() != 1 {
		t.Fatalf("X-Arc-Only must not bypass parent auth middleware: code=%d tasksCalls=%d", unauthRec.Code, tasksCalls.Load())
	}

	// 3. Action with X-Arc-Revalidate: none skips revalidation completely (1 NDJSON frame).
	noRevalReq := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.ping", strings.NewReader(`{}`))
	noRevalReq.Header.Set("Content-Type", "application/json")
	noRevalReq.Header.Set("Accept", "application/x-ndjson")
	noRevalReq.Header.Set("Sec-Fetch-Site", "same-origin")
	noRevalReq.Header.Set("X-Auth", "ok")
	noRevalReq.Header.Set("X-Arc-Route", "/projects/42/tasks")
	noRevalReq.Header.Set("X-Arc-Revalidate", "none")
	noRevalRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(noRevalRec, noRevalReq)
	lines := strings.Split(strings.TrimSpace(noRevalRec.Body.String()), "\n")
	if noRevalRec.Code != http.StatusOK || len(lines) != 1 || tasksCalls.Load() != 1 {
		t.Fatalf("X-Arc-Revalidate: none should emit 1 frame and run 0 loaders: code=%d lines=%d tasksCalls=%d body=%s",
			noRevalRec.Code, len(lines), tasksCalls.Load(), noRevalRec.Body.String())
	}

	// 4. Action with X-Arc-Only: tasks revalidates ONLY tasks loader.
	scopedReq := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.ping", strings.NewReader(`{}`))
	scopedReq.Header.Set("Content-Type", "application/json")
	scopedReq.Header.Set("Accept", "application/x-ndjson")
	scopedReq.Header.Set("Sec-Fetch-Site", "same-origin")
	scopedReq.Header.Set("X-Auth", "ok")
	scopedReq.Header.Set("X-Arc-Route", "/projects/42/tasks")
	scopedReq.Header.Set("X-Arc-Only", "tasks")
	scopedRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(scopedRec, scopedReq)
	lines = strings.Split(strings.TrimSpace(scopedRec.Body.String()), "\n")
	if scopedRec.Code != http.StatusOK || len(lines) != 2 || rootCalls.Load() != 0 || projCalls.Load() != 0 || tasksCalls.Load() != 2 {
		t.Fatalf("scoped action revalidation failed: code=%d lines=%d calls=(%d,%d,%d) body=%s",
			scopedRec.Code, len(lines), rootCalls.Load(), projCalls.Load(), tasksCalls.Load(), scopedRec.Body.String())
	}

	// 5. w.ClearClientCache() emits X-Arc-Clear-Cache: 1.
	logoutReq := httptest.NewRequest("POST", "http://example.com/_arc/action/auth.logout", strings.NewReader(`{}`))
	logoutReq.Header.Set("Content-Type", "application/json")
	logoutReq.Header.Set("Accept", "application/x-ndjson")
	logoutReq.Header.Set("Sec-Fetch-Site", "same-origin")
	logoutReq.Header.Set("X-Arc-Revalidate", "none")
	logoutRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK || logoutRec.Header().Get("X-Arc-Clear-Cache") != "1" {
		t.Fatalf("expected X-Arc-Clear-Cache: 1, got code=%d hdr=%q", logoutRec.Code, logoutRec.Header().Get("X-Arc-Clear-Cache"))
	}
}

func TestQueryAndRevalidationReviewRegressions(t *testing.T) {
	// 1. Action with X-Arc-Only returning Redirect strips X-Arc-Only so destination loaders run.
	var rootCalls, projCalls, otherCalls atomic.Int32
	app := arc.New(
		arc.WithDevServer("http://localhost:5173", "src/main.tsx"),
		arc.WithLogger(slog.New(slog.DiscardHandler)),
	)
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (string, error) {
		rootCalls.Add(1)
		return "root", nil
	})
	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (string, error) {
		projCalls.Add(1)
		return r.PathValue("id"), nil
	}, arc.Parent(root))
	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (string, error) {
		return "tasks", nil
	}, arc.Parent(proj))
	arc.Page(app, "/other", "other", func(ctx context.Context, w *arc.Responder, r *http.Request) (string, error) {
		otherCalls.Add(1)
		return "other", nil
	}, arc.Parent(root))
	arc.Action(app, "tasks.move", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		return struct{}{}, arc.Redirect("/other", http.StatusSeeOther)
	})

	// 1a. X-Arc-Only: project overrides X-Arc-Loaded: root,project:id=42.
	onlyLoadedReq := httptest.NewRequest("GET", "http://example.com/projects/42/tasks", nil)
	onlyLoadedReq.Header.Set("Accept", "application/x-ndjson")
	onlyLoadedReq.Header.Set("X-Arc-Loaded", "root,project:id=42")
	onlyLoadedReq.Header.Set("X-Arc-Only", "project")
	onlyLoadedRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(onlyLoadedRec, onlyLoadedReq)
	if onlyLoadedRec.Code != http.StatusOK || projCalls.Load() != 1 || rootCalls.Load() != 0 {
		t.Fatalf("X-Arc-Only must override X-Arc-Loaded: code=%d root=%d proj=%d", onlyLoadedRec.Code, rootCalls.Load(), projCalls.Load())
	}

	// 1b. Redirecting action with X-Arc-Only: tasks strips X-Arc-Only for destination /other.
	redirReq := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.move", strings.NewReader(`{}`))
	redirReq.Header.Set("Content-Type", "application/json")
	redirReq.Header.Set("Accept", "application/x-ndjson")
	redirReq.Header.Set("Sec-Fetch-Site", "same-origin")
	redirReq.Header.Set("X-Arc-Route", "/projects/42/tasks")
	redirReq.Header.Set("X-Arc-Only", "tasks")
	redirRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(redirRec, redirReq)
	if redirRec.Code != http.StatusOK || otherCalls.Load() != 1 || rootCalls.Load() != 1 {
		t.Fatalf("action redirect must strip X-Arc-Only and run destination loaders: code=%d root=%d other=%d body=%s",
			redirRec.Code, rootCalls.Load(), otherCalls.Load(), redirRec.Body.String())
	}

	// 2. Unmarshalable query output returns clean 500 JSON without Cache-Control, and NaN/Inf floats return 400.
	type floatIn struct {
		Min float64 `json:"min"`
	}
	prodApp := arc.New(arc.WithLogger(slog.New(slog.DiscardHandler)))
	arc.Query(prodApp, "bad.json", func(ctx context.Context, w *arc.Responder, r *http.Request, in floatIn) (map[string]float64, error) {
		w.SetCacheControl(arc.CacheControl{Public: true, MaxAge: time.Minute})
		return map[string]float64{"val": math.NaN()}, nil
	})
	badRec := httptest.NewRecorder()
	prodApp.Handler().ServeHTTP(badRec, httptest.NewRequest("GET", "http://example.com/_arc/query/bad.json", nil))
	if badRec.Code != http.StatusInternalServerError {
		t.Fatalf("unmarshalable query output must return 500, got %d: %s", badRec.Code, badRec.Body.String())
	}
	if cc := badRec.Header().Get("Cache-Control"); cc != "" {
		t.Fatalf("failed query marshal must not emit Cache-Control, got %q", cc)
	}
	var badBody map[string]any
	if err := json.Unmarshal(badRec.Body.Bytes(), &badBody); err != nil || badBody["ok"] != false || badBody["error"] != "query failed" {
		t.Fatalf("expected generic 500 JSON error, got %q (err=%v)", badRec.Body.String(), err)
	}
	for _, raw := range []string{"NaN", "Inf", "-Inf"} {
		nanRec := httptest.NewRecorder()
		prodApp.Handler().ServeHTTP(nanRec, httptest.NewRequest("GET", "http://example.com/_arc/query/bad.json?min="+raw, nil))
		if nanRec.Code != http.StatusBadRequest {
			t.Fatalf("float query param %q must return 400, got %d: %s", raw, nanRec.Code, nanRec.Body.String())
		}
	}

	// 3. Embedded anonymous struct (value + pointer + outer-field shadowing) in query input.
	type Pagination struct {
		Page  int `json:"page"`
		Limit int `json:"limit"`
	}
	type OptionalFilter struct {
		Status string `json:"status"`
	}
	type listIn struct {
		Pagination
		*OptionalFilter
		Limit int `json:"limit"` // shadows Pagination.Limit
	}
	type listOut struct {
		Page         int    `json:"page"`
		OuterLimit   int    `json:"outerLimit"`
		InnerLimit   int    `json:"innerLimit"`
		HasFilter    bool   `json:"hasFilter"`
		FilterStatus string `json:"filterStatus"`
	}
	arc.Query(prodApp, "items.list", func(ctx context.Context, w *arc.Responder, r *http.Request, in listIn) (listOut, error) {
		out := listOut{
			Page:       in.Page,
			OuterLimit: in.Limit,
			InnerLimit: in.Pagination.Limit,
			HasFilter:  in.OptionalFilter != nil,
		}
		if in.OptionalFilter != nil {
			out.FilterStatus = in.OptionalFilter.Status
		}
		return out, nil
	})

	// Unused pointer embedded struct stays nil; outer field shadows embedded field.
	embRec1 := httptest.NewRecorder()
	prodApp.Handler().ServeHTTP(embRec1, httptest.NewRequest("GET", "http://example.com/_arc/query/items.list?page=3&limit=25", nil))
	var embResp1 struct {
		OK   bool    `json:"ok"`
		Data listOut `json:"data"`
	}
	if err := json.Unmarshal(embRec1.Body.Bytes(), &embResp1); err != nil || !embResp1.OK {
		t.Fatalf("embedded query failed: code=%d body=%s err=%v", embRec1.Code, embRec1.Body.String(), err)
	}
	if embResp1.Data.Page != 3 || embResp1.Data.OuterLimit != 25 || embResp1.Data.InnerLimit != 0 || embResp1.Data.HasFilter {
		t.Fatalf("unexpected embedded decode without filter: %+v", embResp1.Data)
	}

	// Present query param allocates pointer embedded struct cleanly.
	embRec2 := httptest.NewRecorder()
	prodApp.Handler().ServeHTTP(embRec2, httptest.NewRequest("GET", "http://example.com/_arc/query/items.list?page=2&status=open", nil))
	var embResp2 struct {
		OK   bool    `json:"ok"`
		Data listOut `json:"data"`
	}
	if err := json.Unmarshal(embRec2.Body.Bytes(), &embResp2); err != nil || !embResp2.OK {
		t.Fatalf("embedded pointer query failed: code=%d body=%s err=%v", embRec2.Code, embRec2.Body.String(), err)
	}
	if embResp2.Data.Page != 2 || !embResp2.Data.HasFilter || embResp2.Data.FilterStatus != "open" {
		t.Fatalf("unexpected embedded decode with filter: %+v", embResp2.Data)
	}
}
