package arc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yarlson/arc"
)

type ctxUserKey struct{}

func TestRouteMiddlewareRunsSequentiallyAndBlocksChildLoadersOnAuthFailure(t *testing.T) {
	var order []string
	var childLoaderCalls atomic.Int32

	requireAuth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, "auth")
			c, err := r.Cookie("session")
			if err != nil || c.Value == "" {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			ctx := context.WithValue(r.Context(), ctxUserKey{}, c.Value)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
	pageMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, "page")
			next.ServeHTTP(w, r)
		})
	}

	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	protected := arc.Layout(app, "/admin", "admin", func(ctx context.Context, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Use(requireAuth))

	arc.Page(app, "/admin/secrets", "secrets", func(ctx context.Context, r *http.Request) (map[string]string, error) {
		childLoaderCalls.Add(1)
		user, _ := ctx.Value(ctxUserKey{}).(string)
		return map[string]string{"user": user}, nil
	}, arc.Parent(protected), arc.Use(pageMW))

	// 1. Unauthenticated HTML GET -> 302 /login, child loader NEVER runs.
	order = nil
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/admin/secrets", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
		t.Fatalf("expected 302 -> /login, got %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if childLoaderCalls.Load() != 0 {
		t.Fatalf("child loader ran despite auth middleware redirect! calls=%d", childLoaderCalls.Load())
	}

	// 2. Unauthenticated NDJSON soft nav -> 200 NDJSON redirect frame, child loader NEVER runs.
	order = nil
	ndReq := httptest.NewRequest("GET", "http://example.com/admin/secrets", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	if ndRec.Code != http.StatusOK || !strings.Contains(ndRec.Body.String(), `"kind":"redirect"`) || !strings.Contains(ndRec.Body.String(), `"/login"`) {
		t.Fatalf("expected NDJSON redirect frame, got %d: %s", ndRec.Code, ndRec.Body.String())
	}
	if childLoaderCalls.Load() != 0 {
		t.Fatalf("child loader ran on NDJSON auth failure! calls=%d", childLoaderCalls.Load())
	}

	// 3. Authenticated request -> middleware runs root -> leaf ("auth", "page"), loader receives ctx value.
	order = nil
	authReq := httptest.NewRequest("GET", "http://example.com/admin/secrets", nil)
	authReq.Header.Set("Accept", "application/x-ndjson")
	authReq.AddCookie(&http.Cookie{Name: "session", Value: "ada"})
	authRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK || !strings.Contains(authRec.Body.String(), `"user":"ada"`) {
		t.Fatalf("expected authenticated payload, got %d: %s", authRec.Code, authRec.Body.String())
	}
	if strings.Join(order, ",") != "auth,page" {
		t.Fatalf("expected middleware order auth,page, got %v", order)
	}
}

func TestActionMiddlewareAndRevalidationAuthRevoke(t *testing.T) {
	var appMWCalls, actionMWCalls, handlerCalls atomic.Int32

	appMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			appMWCalls.Add(1)
			next.ServeHTTP(w, r)
		})
	}
	requireHeader := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actionMWCalls.Add(1)
			if r.Header.Get("X-Token") != "valid" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	requireSession := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie("session")
			if err != nil || c.Value == "" {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	app := arc.New(arc.WithActionMiddleware(appMW))
	arc.Page(app, "/dashboard", "dashboard", func(ctx context.Context, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Use(requireSession))

	arc.Action(app, "secret.mutate", func(ctx context.Context, r *http.Request, in struct{}) (struct{}, error) {
		handlerCalls.Add(1)
		return struct{}{}, nil
	}, arc.ActionUse(requireHeader))

	arc.Action(app, "auth.logout", func(ctx context.Context, r *http.Request, in struct{}) (struct{}, error) {
		arc.SetCookie(ctx, &http.Cookie{Name: "session", Value: "", Path: "/", MaxAge: -1})
		return struct{}{}, nil
	})

	// 1. Unauthorized action blocked by ActionUse middleware before handler runs.
	req := httptest.NewRequest("POST", "http://example.com/_arc/action/secret.mutate", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || handlerCalls.Load() != 0 || appMWCalls.Load() != 1 || actionMWCalls.Load() != 1 {
		t.Fatalf("unexpected unauthorized action result: code=%d handler=%d appMW=%d actMW=%d",
			rec.Code, handlerCalls.Load(), appMWCalls.Load(), actionMWCalls.Load())
	}

	// 2. Logout action on protected /dashboard revokes session cookie -> revalidation middleware emits NDJSON redirect!
	logoutReq := httptest.NewRequest("POST", "http://example.com/_arc/action/auth.logout", strings.NewReader(`{}`))
	logoutReq.Header.Set("Content-Type", "application/json")
	logoutReq.Header.Set("Accept", "application/x-ndjson")
	logoutReq.Header.Set("Sec-Fetch-Site", "same-origin")
	logoutReq.Header.Set("X-Arc-Route", "/dashboard")
	logoutReq.AddCookie(&http.Cookie{Name: "session", Value: "ada"})
	logoutRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(logoutRec, logoutReq)

	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout expected 200 NDJSON, got %d", logoutRec.Code)
	}
	lines := strings.Split(strings.TrimSpace(logoutRec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON frames (action + redirect), got %d:\n%s", len(lines), logoutRec.Body.String())
	}
	var redirFrame struct {
		Kind     string `json:"kind"`
		Location string `json:"location"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &redirFrame); err != nil {
		t.Fatalf("invalid redirect frame: %v", err)
	}
	if redirFrame.Kind != "redirect" || redirFrame.Location != "/login" {
		t.Fatalf("expected redirect to /login on revalidation auth revoke, got %+v", redirFrame)
	}
}
