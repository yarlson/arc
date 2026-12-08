package arc_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

type rootData struct {
	User string `json:"user"`
}

type projectData struct {
	ProjectID string `json:"projectId"`
}

type statsData struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

type tasksData struct {
	Title string               `json:"title"`
	Stats arc.Defer[statsData] `json:"stats"`
	Risky arc.Defer[string]    `json:"risky"`
}

type settingsData struct {
	Region string `json:"region"`
}

func TestInitialGetRendersDynamicHeadAndStreamsDeferredGoroutines(t *testing.T) {
	gate := make(chan struct{})
	app := arc.New(arc.WithEntry("/assets/main.js", "/assets/main.css"))

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	}, arc.Meta(func(d rootData) arc.Head {
		return arc.Head{Title: "Arc"}
	}))

	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (projectData, error) {
		return projectData{ProjectID: r.PathValue("id")}, nil
	}, arc.Parent(root))

	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (tasksData, error) {
		return tasksData{
			Title: "Sprint </script><script>alert(1)</script>\u2028",
			Stats: arc.Async(ctx, func(ctx context.Context) (statsData, error) {
				<-gate
				return statsData{Done: 5, Total: 8}, nil
			}),
			Risky: arc.Async(ctx, func(ctx context.Context) (string, error) {
				panic("secret db error")
			}),
		}, nil
	}, arc.Parent(proj), arc.Meta(func(d tasksData) arc.Head {
		return arc.Head{
			Title:       "Tasks · Arc",
			Description: `Safe <"desc">`,
		}
	}))

	close(gate)

	req := httptest.NewRequest("GET", "http://example.com/projects/42/tasks", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	body := rec.Body.String()

	if !strings.Contains(body, "<title>Tasks · Arc</title>") {
		t.Fatalf("missing dynamic title in HTML:\n%s", body)
	}
	if !strings.Contains(body, `rel="stylesheet" href="/assets/main.css"`) {
		t.Fatalf("missing stylesheet link in HTML:\n%s", body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("XSS script breakout detected in HTML:\n%s", body)
	}
	if strings.Contains(body, "\u2028") {
		t.Fatalf("unescaped U+2028 found in HTML:\n%s", body)
	}
	if strings.Contains(body, "secret db error") {
		t.Fatalf("raw panic message leaked to client:\n%s", body)
	}
	if !strings.Contains(body, `"done":5,"total":8`) {
		t.Fatalf("missing resolved deferred stats in HTML:\n%s", body)
	}
	if !strings.Contains(body, `"ok":false,"error":"deferred load failed"`) {
		t.Fatalf("missing sanitized panic error frame in HTML:\n%s", body)
	}
}

func TestSoftNavSkipsAlreadyLoadedParentLayouts(t *testing.T) {
	var rootRuns, projRuns, settingsRuns atomic.Int32
	app := arc.New()

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		rootRuns.Add(1)
		return rootData{User: "Yaroslav"}, nil
	})
	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (projectData, error) {
		projRuns.Add(1)
		return projectData{ProjectID: r.PathValue("id")}, nil
	}, arc.Parent(root))
	arc.Page(app, "/projects/{id}/settings", "settings", func(ctx context.Context, w *arc.Responder, r *http.Request) (settingsData, error) {
		settingsRuns.Add(1)
		return settingsData{Region: "eu-central-1"}, nil
	}, arc.Parent(proj))

	req := httptest.NewRequest("GET", "http://example.com/projects/42/settings", nil)
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("X-Arc-Loaded", "root,project")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rootRuns.Load() != 0 || projRuns.Load() != 0 || settingsRuns.Load() != 1 {
		t.Fatalf("expected root=0 proj=0 settings=1, got root=%d proj=%d settings=%d",
			rootRuns.Load(), projRuns.Load(), settingsRuns.Load())
	}

	var frame struct {
		Kind    string   `json:"kind"`
		Chain   []string `json:"chain"`
		Matches []struct {
			ID   string       `json:"id"`
			Data settingsData `json:"data"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(rec.Body.String())), &frame); err != nil {
		t.Fatalf("invalid NDJSON frame: %v\nbody=%s", err, rec.Body.String())
	}
	if frame.Kind != "init" || len(frame.Chain) != 3 || len(frame.Matches) != 1 || frame.Matches[0].Data.Region != "eu-central-1" {
		t.Fatalf("unexpected soft-nav frame: %+v", frame)
	}
}

func TestClientDisconnectCancelsDeferredGoroutines(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})

	app := arc.New()
	arc.Page(app, "/slow", "slow", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"slow": arc.Async(ctx, func(ctx context.Context) (string, error) {
				close(started)
				<-ctx.Done()
				close(canceled)
				return "", ctx.Err()
			}),
		}, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "http://example.com/slow", nil).WithContext(ctx)
	req.Header.Set("Accept", "application/x-ndjson")
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		app.Handler().ServeHTTP(rec, req)
		close(done)
	}()

	<-started
	cancel()
	<-canceled
	<-done
}

func TestLoaderRedirectWorksForBothHTMLAndNDJSON(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/private", "private", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, arc.Redirect("/login", http.StatusFound)
	})

	// HTML GET -> 302
	reqHTML := httptest.NewRequest("GET", "http://example.com/private", nil)
	recHTML := httptest.NewRecorder()
	app.Handler().ServeHTTP(recHTML, reqHTML)
	if recHTML.Code != http.StatusFound || recHTML.Header().Get("Location") != "/login" {
		t.Fatalf("expected 302 -> /login, got %d -> %q", recHTML.Code, recHTML.Header().Get("Location"))
	}

	// NDJSON GET -> {"kind":"redirect","location":"/login"}
	reqJSON := httptest.NewRequest("GET", "http://example.com/private", nil)
	reqJSON.Header.Set("Accept", "application/x-ndjson")
	recJSON := httptest.NewRecorder()
	app.Handler().ServeHTTP(recJSON, reqJSON)
	if !strings.Contains(recJSON.Body.String(), `"kind":"redirect"`) || !strings.Contains(recJSON.Body.String(), `"/login"`) {
		t.Fatalf("expected NDJSON redirect frame, got %s", recJSON.Body.String())
	}
}

func TestLoaderPanicRecoversWithoutCrashingOrLeaking(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/boom", "boom", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		panic("sensitive internal stack")
	})

	req := httptest.NewRequest("GET", "http://example.com/boom", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sensitive internal stack") {
		t.Fatalf("panic detail leaked: %s", rec.Body.String())
	}
}

func TestLoaderRejectsOpenRedirectAndNeverSkipsLeafRoute(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/evil", "evil", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, arc.Redirect("https://evil.example/phish", http.StatusFound)
	})
	arc.Page(app, "/leaf", "leaf", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		return map[string]string{"ok": "yes"}, nil
	})

	// 1. External loader redirect rejected with 400
	badReq := httptest.NewRequest("GET", "http://example.com/evil", nil)
	badRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for external loader redirect, got %d", badRec.Code)
	}

	// 2. X-Arc-Loaded containing leaf route ID must NOT skip the leaf
	leafReq := httptest.NewRequest("GET", "http://example.com/leaf", nil)
	leafReq.Header.Set("Accept", "application/x-ndjson")
	leafReq.Header.Set("X-Arc-Loaded", "leaf")
	leafRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(leafRec, leafReq)
	if !strings.Contains(leafRec.Body.String(), `"ok":"yes"`) {
		t.Fatalf("leaf route was skipped unexpectedly: %s", leafRec.Body.String())
	}
}

func TestParamAwareIntermediateLayoutReuse(t *testing.T) {
	var rootRuns, projRuns, tasksRuns, settingsRuns atomic.Int32
	app := arc.New()

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		rootRuns.Add(1)
		return rootData{User: "Yaroslav"}, nil
	})
	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (projectData, error) {
		projRuns.Add(1)
		return projectData{ProjectID: r.PathValue("id")}, nil
	}, arc.Parent(root))
	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		tasksRuns.Add(1)
		return map[string]string{"view": "tasks", "id": r.PathValue("id")}, nil
	}, arc.Parent(proj))
	arc.Page(app, "/projects/{id}/settings", "settings", func(ctx context.Context, w *arc.Responder, r *http.Request) (settingsData, error) {
		settingsRuns.Add(1)
		return settingsData{Region: "eu-central-1"}, nil
	}, arc.Parent(proj))

	// 1. Initial load emits layoutKeys: {"root":"","project":"id=42"}
	req1 := httptest.NewRequest("GET", "http://example.com/projects/42/tasks", nil)
	req1.Header.Set("Accept", "application/x-ndjson")
	rec1 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec1, req1)

	var frame1 struct {
		LayoutKeys map[string]string `json:"layoutKeys"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(rec1.Body.String())), &frame1); err != nil {
		t.Fatalf("invalid init frame: %v", err)
	}
	if frame1.LayoutKeys["root"] != "" || frame1.LayoutKeys["project"] != "id=42" {
		t.Fatalf("unexpected layoutKeys: %+v", frame1.LayoutKeys)
	}

	// 2. Navigate /projects/42/tasks -> /projects/42/settings with matching key: BOTH root and project skipped!
	rootRuns.Store(0)
	projRuns.Store(0)
	req2 := httptest.NewRequest("GET", "http://example.com/projects/42/settings", nil)
	req2.Header.Set("Accept", "application/x-ndjson")
	req2.Header.Set("X-Arc-Loaded", "root,project:id=42")
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, req2)
	if rootRuns.Load() != 0 || projRuns.Load() != 0 || settingsRuns.Load() != 1 {
		t.Fatalf("same project param should skip root & project: root=%d proj=%d settings=%d",
			rootRuns.Load(), projRuns.Load(), settingsRuns.Load())
	}

	// 3. Navigate /projects/42/settings -> /projects/99/tasks with old key: root skipped, project RELOADED!
	rootRuns.Store(0)
	projRuns.Store(0)
	tasksRuns.Store(0)
	req3 := httptest.NewRequest("GET", "http://example.com/projects/99/tasks", nil)
	req3.Header.Set("Accept", "application/x-ndjson")
	req3.Header.Set("X-Arc-Loaded", "root,project:id=42")
	rec3 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec3, req3)
	if rootRuns.Load() != 0 || projRuns.Load() != 1 || tasksRuns.Load() != 1 {
		t.Fatalf("changed project param must reload project: root=%d proj=%d tasks=%d",
			rootRuns.Load(), projRuns.Load(), tasksRuns.Load())
	}
	if !strings.Contains(rec3.Body.String(), `"project":"id=99"`) {
		t.Fatalf("expected updated layoutKeys for id=99: %s", rec3.Body.String())
	}
}

func TestParentFailureCancelsDescendantLoadersImmediately(t *testing.T) {
	t.Run("parent redirect cancels blocked child loader", func(t *testing.T) {
		childStarted := make(chan struct{})
		childErrCh := make(chan error, 1)

		app := arc.New()
		root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
			<-childStarted
			w.SetCookie(&http.Cookie{Name: "flash", Value: "login"})
			return rootData{}, arc.Redirect("/login", http.StatusFound)
		})
		arc.Page(app, "/dashboard", "dashboard", func(ctx context.Context, w *arc.Responder, r *http.Request) (settingsData, error) {
			close(childStarted)
			<-ctx.Done()
			childErrCh <- ctx.Err()
			return settingsData{}, ctx.Err()
		}, arc.Parent(root))

		reqCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		req := httptest.NewRequest("GET", "http://example.com/dashboard", nil).WithContext(reqCtx)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
			t.Fatalf("expected 302 -> /login, got %d -> %q", rec.Code, rec.Header().Get("Location"))
		}
		if !strings.Contains(rec.Header().Get("Set-Cookie"), "flash=login") {
			t.Fatalf("expected parent redirect cookie, got %q", rec.Header().Get("Set-Cookie"))
		}
		if err := <-childErrCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected child loader to receive context.Canceled, got %v", err)
		}
	})

	t.Run("parent panic cancels blocked child loader", func(t *testing.T) {
		childStarted := make(chan struct{})
		childErrCh := make(chan error, 1)

		app := arc.New()
		root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
			<-childStarted
			panic("boom")
		})
		arc.Page(app, "/panic-child", "child", func(ctx context.Context, w *arc.Responder, r *http.Request) (settingsData, error) {
			close(childStarted)
			<-ctx.Done()
			childErrCh <- ctx.Err()
			return settingsData{}, ctx.Err()
		}, arc.Parent(root))

		reqCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		req := httptest.NewRequest("GET", "http://example.com/panic-child", nil).WithContext(reqCtx)
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if err := <-childErrCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected child loader to receive context.Canceled, got %v", err)
		}
	})

	t.Run("child StatusError does not cancel ancestor layout", func(t *testing.T) {
		childFailed := make(chan struct{})

		app := arc.New()
		root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
			select {
			case <-childFailed:
				return rootData{User: "StillMounted"}, nil
			case <-ctx.Done():
				return rootData{}, ctx.Err()
			}
		})
		arc.Page(app, "/missing", "missing", func(ctx context.Context, w *arc.Responder, r *http.Request) (settingsData, error) {
			defer close(childFailed)
			return settingsData{}, arc.NotFound("not here")
		}, arc.Parent(root))

		req := httptest.NewRequest("GET", "http://example.com/missing", nil)
		req.Header.Set("Accept", "application/x-ndjson")
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"StillMounted"`) {
			t.Fatalf("expected ancestor layout data to survive child StatusError: %s", rec.Body.String())
		}
	})
}

type ctxNonceKey struct{}

func TestWithCSPNonceAddsEscapedNonceToShellAndStreamedScripts(t *testing.T) {
	t.Run("middleware nonce flows to bootstrap, entry, and streamed defer scripts", func(t *testing.T) {
		cspMW := func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nonce := "n-12345"
				w.Header().Set("Content-Security-Policy", "script-src 'nonce-"+nonce+"'")
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxNonceKey{}, nonce)))
			})
		}

		app := arc.New(
			arc.WithEntry("/assets/main.js"),
			arc.WithMiddleware(cspMW),
			arc.WithCSPNonce(func(r *http.Request) string {
				v, _ := r.Context().Value(ctxNonceKey{}).(string)
				return v
			}),
		)
		arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
			return map[string]any{
				"late": arc.Async(ctx, func(ctx context.Context) (string, error) {
					return "streamed", nil
				}),
			}, nil
		})

		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/", nil))
		body := rec.Body.String()

		for _, want := range []string{
			`<script nonce="n-12345">window.__ARC_INIT__=`,
			`<script nonce="n-12345" type="module" src="/assets/main.js"></script>`,
			`<script nonce="n-12345">__ARC_PUSH__(`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q in HTML:\n%s", want, body)
			}
		}
		if strings.Contains(body, "<script>") || strings.Contains(body, "<script type=") {
			t.Errorf("found script tag missing nonce attribute:\n%s", body)
		}
	})

	t.Run("empty nonce omits attribute and unsafe nonce is HTML-escaped", func(t *testing.T) {
		app := arc.New(
			arc.WithEntry("/assets/main.js"),
			arc.WithCSPNonce(func(r *http.Request) string {
				return r.Header.Get("X-Test-Nonce")
			}),
		)
		arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
			return map[string]any{
				"late": arc.Async(ctx, func(ctx context.Context) (string, error) { return "ok", nil }),
			}, nil
		})

		// Empty nonce -> no nonce attribute anywhere.
		emptyRec := httptest.NewRecorder()
		app.Handler().ServeHTTP(emptyRec, httptest.NewRequest("GET", "http://example.com/", nil))
		if strings.Contains(emptyRec.Body.String(), "nonce=") {
			t.Fatalf("empty nonce must omit nonce attribute:\n%s", emptyRec.Body.String())
		}

		// Unsafe nonce -> HTML-escaped in both shell and streamed script.
		xssReq := httptest.NewRequest("GET", "http://example.com/", nil)
		xssReq.Header.Set("X-Test-Nonce", `"><script>alert(1)</script>`)
		xssRec := httptest.NewRecorder()
		app.Handler().ServeHTTP(xssRec, xssReq)
		body := xssRec.Body.String()
		if strings.Contains(body, `<script>alert(1)</script>`) {
			t.Fatalf("unescaped nonce broke out of script attribute:\n%s", body)
		}
		if !strings.Contains(body, `nonce="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`) {
			t.Fatalf("expected HTML-escaped nonce attribute:\n%s", body)
		}
	})
}

func TestRichHeadTitleTemplateHTMLAttrsMetaLinksAndJSONLD(t *testing.T) {
	app := arc.New(
		arc.WithEntry("/assets/main.js"),
		arc.WithCSPNonce(func(r *http.Request) string { return "head-nonce" }),
	)

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Meta(func(struct{}) arc.Head {
		return arc.Head{
			Title:         "Arc Home",
			TitleTemplate: "%s · Arc",
			Lang:          "uk",
			Dir:           "rtl",
			HTMLClass:     "theme-editorial",
			Meta: []arc.HeadTag{
				{Name: "theme-color", Content: "#111111"},
				{Name: "author", Content: "Arc Team"},
			},
			Links: []arc.HeadLink{
				{Rel: "icon", Href: "/favicon.ico", Type: "image/x-icon"},
			},
		}
	}))

	// Index route sets no Title -> keeps root's own Title without self-applying TitleTemplate.
	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))

	// Child route sets Title + rich SEO/OG/Twitter/Meta/Links/JSONLD.
	arc.Page(app, "/posts/{slug}", "post", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Meta(func(struct{}) arc.Head {
		return arc.Head{
			Title:         "100%s Pure Go",
			Description:   "Post summary",
			Robots:        "index, follow",
			Canonical:     "https://example.com/posts/pure-go",
			OGTitle:       "Pure Go OG",
			OGDescription: "OG summary",
			OGType:        "article",
			OGURL:         "https://example.com/posts/pure-go",
			OGImage:       "https://example.com/og.png",
			TwitterCard:   "summary_large_image",
			Meta: []arc.HeadTag{
				{Name: "theme-color", Content: "#222222"},
				{Property: "article:section", Content: "Engineering"},
			},
			Links: []arc.HeadLink{
				{Rel: "alternate", Href: "/rss.xml", Type: "application/rss+xml"},
				{Rel: "preload", Href: "/fonts/inter.woff2", As: "font", Type: "font/woff2", CrossOrigin: "anonymous"},
			},
			JSONLD: map[string]any{
				"@context": "https://schema.org",
				"@type":    "Article",
				"headline": "Safe </script><script>alert(1)</script> \u2028\u2029",
			},
		}
	}))

	// 1. Root index keeps root's own Title (TitleTemplate does NOT apply to declaring route).
	homeRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(homeRec, httptest.NewRequest("GET", "http://example.com/", nil))
	homeHTML := homeRec.Body.String()
	for _, want := range []string{
		`<html lang="uk" dir="rtl" class="theme-editorial">`,
		`<title>Arc Home</title>`,
		`<meta data-arc-head="1" name="theme-color" content="#111111">`,
		`<link data-arc-head="1" rel="icon" href="/favicon.ico" type="image/x-icon">`,
	} {
		if !strings.Contains(homeHTML, want) {
			t.Errorf("home HTML missing %q:\n%s", want, homeHTML)
		}
	}
	if strings.Contains(homeHTML, "Arc Home · Arc") {
		t.Errorf("TitleTemplate must not apply to declaring route itself:\n%s", homeHTML)
	}

	// 2. Child page composes TitleTemplate, merges/deduplicates Meta, appends Links, and escapes JSONLD with nonce.
	postRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(postRec, httptest.NewRequest("GET", "http://example.com/posts/pure-go", nil))
	postHTML := postRec.Body.String()
	for _, want := range []string{
		`<html lang="uk" dir="rtl" class="theme-editorial">`,
		`<title>100%s Pure Go · Arc</title>`,
		`<meta name="robots" content="index, follow">`,
		`<meta property="og:description" content="OG summary">`,
		`<meta property="og:type" content="article">`,
		`<meta property="og:url" content="https://example.com/posts/pure-go">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta data-arc-head="1" name="theme-color" content="#222222">`,
		`<meta data-arc-head="1" name="author" content="Arc Team">`,
		`<meta data-arc-head="1" property="article:section" content="Engineering">`,
		`<link data-arc-head="1" rel="icon" href="/favicon.ico" type="image/x-icon">`,
		`<link data-arc-head="1" rel="alternate" href="/rss.xml" type="application/rss&#43;xml">`,
		`<link data-arc-head="1" rel="preload" href="/fonts/inter.woff2" type="font/woff2" as="font" crossorigin="anonymous">`,
		`<script data-arc-head="1" nonce="head-nonce" type="application/ld+json">{`,
		`\u003c/script\u003e`,
		`\u2028\u2029`,
	} {
		if !strings.Contains(postHTML, want) {
			t.Errorf("post HTML missing %q:\n%s", want, postHTML)
		}
	}
	if strings.Contains(postHTML, `content="#111111"`) {
		t.Errorf("child Meta tag should override parent tag with same name:\n%s", postHTML)
	}
	if strings.Contains(postHTML, `</script><script>alert(1)`) {
		t.Errorf("unescaped </script> in JSON-LD:\n%s", postHTML)
	}

	// 3. NDJSON payload carries extended head fields per route (including titleTemplate).
	ndReq := httptest.NewRequest("GET", "http://example.com/posts/pure-go", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	ndBody := ndRec.Body.String()
	for _, want := range []string{
		`"title":"100%s Pure Go · Arc"`,
		`"titleTemplate":"%s · Arc"`,
		`"robots":"index, follow"`,
		`"ogDescription":"OG summary"`,
		`"ogType":"article"`,
		`"ogUrl":"https://example.com/posts/pure-go"`,
		`"twitterCard":"summary_large_image"`,
		`"lang":"uk"`,
		`"dir":"rtl"`,
		`"htmlClass":"theme-editorial"`,
		`"jsonLd":{`,
	} {
		if !strings.Contains(ndBody, want) {
			t.Errorf("NDJSON payload missing %q:\n%s", want, ndBody)
		}
	}
}

func TestHeadJSONLDTypedNilAndRawMessageSafety(t *testing.T) {
	type ld struct {
		Type string `json:"@type"`
	}
	app := arc.New(arc.WithEntry("/assets/main.js"))
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Meta(func(struct{}) arc.Head {
		return arc.Head{JSONLD: &ld{Type: "WebSite"}}
	}))
	arc.Page(app, "/typed-nil", "typedNil", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Meta(func(struct{}) arc.Head {
		var nilLD *ld
		return arc.Head{Title: "Nil LD", JSONLD: nilLD}
	}))
	arc.Page(app, "/raw-null", "rawNull", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Meta(func(struct{}) arc.Head {
		return arc.Head{Title: "Raw Null", JSONLD: json.RawMessage(" null ")}
	}))
	arc.Page(app, "/raw-xss", "rawXSS", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Meta(func(struct{}) arc.Head {
		return arc.Head{JSONLD: json.RawMessage(`{"name":"</script><script>alert(1)</script>"}`)}
	}))

	// 1. Typed nil and raw "null" preserve parent WebSite JSON-LD on SSR and omit jsonLd on child NDJSON.
	for _, tc := range []struct {
		path string
		id   string
	}{
		{"/typed-nil", "typedNil"},
		{"/raw-null", "rawNull"},
	} {
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com"+tc.path, nil))
		html := rec.Body.String()
		wantScript := `<script data-arc-head="1" type="application/ld+json">{"@type":"WebSite"}</script>`
		if !strings.Contains(html, wantScript) {
			t.Errorf("%s: expected parent JSON-LD script %s:\n%s", tc.path, wantScript, html)
		}
		if strings.Contains(html, `type="application/ld+json">null<`) {
			t.Errorf("%s: emitted invalid null JSON-LD:\n%s", tc.path, html)
		}

		ndReq := httptest.NewRequest("GET", "http://example.com"+tc.path, nil)
		ndReq.Header.Set("Accept", "application/x-ndjson")
		ndRec := httptest.NewRecorder()
		app.Handler().ServeHTTP(ndRec, ndReq)
		var frame struct {
			Heads map[string]map[string]any `json:"heads"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(ndRec.Body.String())), &frame); err != nil {
			t.Fatalf("%s: invalid NDJSON: %v\n%s", tc.path, err, ndRec.Body.String())
		}
		if _, has := frame.Heads[tc.id]["jsonLd"]; has {
			t.Errorf("%s: expected child head %q to omit jsonLd, got %+v", tc.path, tc.id, frame.Heads[tc.id])
		}
	}

	// 2. json.RawMessage containing </script> is safely escaped.
	xssRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(xssRec, httptest.NewRequest("GET", "http://example.com/raw-xss", nil))
	if strings.Contains(xssRec.Body.String(), `</script><script>alert(1)`) || !strings.Contains(xssRec.Body.String(), `\u003c/script\u003e`) {
		t.Fatalf("json.RawMessage not safely escaped:\n%s", xssRec.Body.String())
	}
}

func TestInitialHTMLPayloadIncludesPagePatternsAndNDJSONOmitsThem(t *testing.T) {
	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))
	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))
	arc.NotFoundPage(app, "notFound", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root))

	htmlRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(htmlRec, httptest.NewRequest("GET", "http://example.com/", nil))
	html := htmlRec.Body.String()
	if !strings.Contains(html, `"patterns":{"home":"/{$}","tasks":"/projects/{id}/tasks"}`) {
		t.Fatalf("expected page patterns in HTML __ARC_INIT__:\n%s", html)
	}

	ndReq := httptest.NewRequest("GET", "http://example.com/", nil)
	ndReq.Header.Set("Accept", "application/x-ndjson")
	ndRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(ndRec, ndReq)
	if strings.Contains(ndRec.Body.String(), `"patterns"`) {
		t.Fatalf("NDJSON init frame must omit patterns:\n%s", ndRec.Body.String())
	}
}
