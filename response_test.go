package arc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

func TestParallelLoadersMergeHeadersAndCookiesDeterministically(t *testing.T) {
	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetHeader("X-Owner", "root")
		w.AddHeader("X-Trace", "root")
		w.SetHeader("Content-Type", "text/plain")
		w.SetHeader("Content-Length", "9999")
		w.SetHeader("Transfer-Encoding", "chunked")
		w.SetCookie(&http.Cookie{Name: "from_root", Value: "1", Path: "/"})
		return struct{}{}, nil
	})
	mid := arc.Layout(app, "/app", "mid", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetHeader("X-Owner", "mid")
		w.AddHeader("X-Trace", "mid")
		w.SetCookie(&http.Cookie{Name: "from_mid", Value: "2", Path: "/"})
		return struct{}{}, nil
	}, arc.Parent(root))
	arc.Page(app, "/app/page", "page", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetHeader("X-Owner", "leaf")
		w.AddHeader("X-Trace", "leaf")
		w.SetCookie(&http.Cookie{Name: "from_leaf", Value: "3", Path: "/"})
		return struct{}{}, nil
	}, arc.Parent(mid))

	// Run multiple iterations so -race exercises parallel scheduling deterministically.
	for range 20 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://example.com/app/page", nil)
		app.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if got := rec.Header().Get("X-Owner"); got != "leaf" {
			t.Fatalf("expected X-Owner=leaf, got %q", got)
		}
		if got := strings.Join(rec.Header().Values("X-Trace"), ","); got != "root,mid,leaf" {
			t.Fatalf("expected X-Trace=root,mid,leaf, got %q", got)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("protected Content-Type was overwritten: %q", ct)
		}
		if cl := rec.Header().Get("Content-Length"); cl == "9999" {
			t.Fatalf("protected Content-Length was overwritten")
		}
		if te := rec.Header().Get("Transfer-Encoding"); te == "chunked" {
			t.Fatalf("protected Transfer-Encoding was overwritten")
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 3 || cookies[0].Name != "from_root" || cookies[1].Name != "from_mid" || cookies[2].Name != "from_leaf" {
			t.Fatalf("expected cookies in chain order [from_root, from_mid, from_leaf], got %+v", cookies)
		}
	}
}

func TestLoaderRedirectAppliesCookiesAndBlocksOpenRedirect(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/oauth", "oauth", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCookie(&http.Cookie{Name: "session", Value: "abc", Path: "/", HttpOnly: true})
		return struct{}{}, arc.Redirect("/dashboard", http.StatusFound)
	})
	arc.Page(app, "/evil", "evil", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		w.SetCookie(&http.Cookie{Name: "session", Value: "should-not-set", Path: "/"})
		return struct{}{}, arc.Redirect("https://evil.example/phish", http.StatusFound)
	})

	// HTML redirect carries Set-Cookie
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/oauth", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("expected 302 -> /dashboard, got %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != "session" || cookies[0].Value != "abc" {
		t.Fatalf("expected session cookie on HTML redirect, got %+v", cookies)
	}

	// NDJSON redirect also carries Set-Cookie
	ndReq := httptest.NewRequest("GET", "http://example.com/oauth", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	if ndRec.Code != http.StatusOK || !strings.Contains(ndRec.Body.String(), `"/dashboard"`) {
		t.Fatalf("expected NDJSON redirect frame, got %d: %s", ndRec.Code, ndRec.Body.String())
	}
	if cookies := ndRec.Result().Cookies(); len(cookies) != 1 || cookies[0].Value != "abc" {
		t.Fatalf("expected session cookie on NDJSON redirect, got %+v", cookies)
	}

	// Open redirect is rejected with 400 and does NOT emit Set-Cookie
	evilRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(evilRec, httptest.NewRequest("GET", "http://example.com/evil", nil))
	if evilRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for open redirect, got %d", evilRec.Code)
	}
	if cookies := evilRec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("open redirect must not emit cookies, got %+v", cookies)
	}
}

func TestActionSetAndDeleteCookiePropagatesToSameRoundTripRevalidation(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/dashboard", "dashboard", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		c, err := r.Cookie("session")
		if err != nil {
			return map[string]string{"user": "anon"}, nil
		}
		return map[string]string{"user": c.Value}, nil
	})
	arc.Action(app, "auth.login", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct {
		User string `json:"user"`
	}) (struct{}, error) {
		w.SetCookie(&http.Cookie{Name: "session", Value: in.User, Path: "/", HttpOnly: true})
		w.SetHeader("X-Auth-Action", "login")
		return struct{}{}, arc.Redirect("/dashboard", http.StatusSeeOther)
	})
	arc.Action(app, "auth.logout", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		w.SetCookie(&http.Cookie{
			Name:    "session",
			Value:   "",
			Path:    "/",
			MaxAge:  -1,
			Expires: time.Unix(0, 0),
		})
		return struct{}{}, nil
	})

	// 1. Login via NDJSON: browser gets Set-Cookie AND revalidated /dashboard sees the new cookie immediately.
	loginReq := httptest.NewRequest("POST", "http://example.com/_arc/action/auth.login", strings.NewReader(`{"user":"ada"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Accept", "application/x-ndjson")
	loginReq.Header.Set("Sec-Fetch-Site", "same-origin")
	loginRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("login: expected 200, got %d: %s", loginRec.Code, loginRec.Body.String())
	}
	if got := loginRec.Header().Get("X-Auth-Action"); got != "login" {
		t.Fatalf("expected X-Auth-Action=login, got %q", got)
	}
	if cookies := loginRec.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != "session" || cookies[0].Value != "ada" {
		t.Fatalf("expected session=ada cookie, got %+v", cookies)
	}
	lines := strings.Split(strings.TrimSpace(loginRec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON frames (action + init), got %d:\n%s", len(lines), loginRec.Body.String())
	}
	var initFrame struct {
		Kind    string `json:"kind"`
		Matches []struct {
			ID   string            `json:"id"`
			Data map[string]string `json:"data"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &initFrame); err != nil {
		t.Fatalf("invalid init frame: %v", err)
	}
	if initFrame.Kind != "init" || len(initFrame.Matches) != 1 || initFrame.Matches[0].Data["user"] != "ada" {
		t.Fatalf("revalidated loader did not see newly set cookie: %+v", initFrame)
	}

	// 2. Logout via NDJSON with existing cookie: revalidated /dashboard sees "anon".
	logoutReq := httptest.NewRequest("POST", "http://example.com/_arc/action/auth.logout", strings.NewReader(`{}`))
	logoutReq.Header.Set("Content-Type", "application/json")
	logoutReq.Header.Set("Accept", "application/x-ndjson")
	logoutReq.Header.Set("Sec-Fetch-Site", "same-origin")
	logoutReq.Header.Set("X-Arc-Route", "/dashboard")
	logoutReq.AddCookie(&http.Cookie{Name: "session", Value: "ada"})
	logoutRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(logoutRec, logoutReq)

	logoutLines := strings.Split(strings.TrimSpace(logoutRec.Body.String()), "\n")
	if len(logoutLines) != 2 {
		t.Fatalf("logout: expected 2 NDJSON frames, got %d:\n%s", len(logoutLines), logoutRec.Body.String())
	}
	if err := json.Unmarshal([]byte(logoutLines[1]), &initFrame); err != nil {
		t.Fatalf("invalid logout init frame: %v", err)
	}
	if initFrame.Matches[0].Data["user"] != "anon" {
		t.Fatalf("revalidated loader still saw deleted cookie: %+v", initFrame)
	}

	// 3. No-JS form login still sets Set-Cookie on 303 redirect.
	formReq := httptest.NewRequest("POST", "http://example.com/_arc/action/auth.login", strings.NewReader("user=grace"))
	formReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	formReq.Header.Set("Sec-Fetch-Site", "same-origin")
	formRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(formRec, formReq)
	if formRec.Code != http.StatusSeeOther || formRec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("no-JS login: expected 303 -> /dashboard, got %d -> %q", formRec.Code, formRec.Header().Get("Location"))
	}
	if cookies := formRec.Result().Cookies(); len(cookies) != 1 || cookies[0].Value != "grace" {
		t.Fatalf("no-JS login: expected session=grace cookie, got %+v", cookies)
	}
}

func TestActionCookiePathScopingAndSessionRotationDedup(t *testing.T) {
	var seenCookies []string
	app := arc.New()
	arc.Page(app, "/admin/panel", "admin", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		seenCookies = nil
		for _, c := range r.Cookies() {
			seenCookies = append(seenCookies, c.Name+"="+c.Value)
		}
		return struct{}{}, nil
	})
	arc.Page(app, "/administrator", "administrator", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		seenCookies = nil
		for _, c := range r.Cookies() {
			seenCookies = append(seenCookies, c.Name+"="+c.Value)
		}
		return struct{}{}, nil
	})
	arc.Action(app, "session.rotate", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		w.SetCookie(&http.Cookie{Name: "session", Value: "", Path: "/", MaxAge: -1})
		w.SetCookie(&http.Cookie{Name: "session", Value: "new-tok", Path: "/"})
		w.SetCookie(&http.Cookie{Name: "admin_only", Value: "yes", Path: "/admin"})
		return struct{}{}, nil
	})

	// 1. Revalidating /admin/panel sees single rotated session cookie + admin_only cookie.
	req := httptest.NewRequest("POST", "http://example.com/_arc/action/session.rotate", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Arc-Route", "/admin/panel")
	req.AddCookie(&http.Cookie{Name: "session", Value: "old-tok"})
	app.Handler().ServeHTTP(httptest.NewRecorder(), req)
	if got := strings.Join(seenCookies, ","); got != "session=new-tok,admin_only=yes" {
		t.Fatalf("/admin/panel cookies = %q, want session=new-tok,admin_only=yes", got)
	}

	// 2. Revalidating /administrator must NOT receive Path=/admin cookie.
	req2 := httptest.NewRequest("POST", "http://example.com/_arc/action/session.rotate", strings.NewReader(`{}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Accept", "application/x-ndjson")
	req2.Header.Set("Sec-Fetch-Site", "same-origin")
	req2.Header.Set("X-Arc-Route", "/administrator")
	req2.AddCookie(&http.Cookie{Name: "session", Value: "old-tok"})
	app.Handler().ServeHTTP(httptest.NewRecorder(), req2)
	if got := strings.Join(seenCookies, ","); got != "session=new-tok" {
		t.Fatalf("/administrator cookies = %q, want session=new-tok", got)
	}
}
