package arc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yarlson/arc"
)

func newFailingApp(opts ...arc.Option) *arc.App {
	app := arc.New(opts...)
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	})
	arc.Page(app, "/boom", "boom", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		panic("secret db password")
	}, arc.Parent(root))
	arc.Page(app, "/fail", "fail", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, errors.New("secret query failed")
	}, arc.Parent(root))
	arc.Page(app, "/slow", "slow", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"later": arc.Async(ctx, func(ctx context.Context) (string, error) {
				return "", errors.New("secret upstream timeout")
			}),
		}, nil
	}, arc.Parent(root))
	arc.Action(app, "explode", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		panic("secret action panic")
	})
	return app
}

func serveNDJSON(t *testing.T, app *arc.App, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://example.com"+target, strings.NewReader("{}"))
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

func TestProductionHidesFailureDetailsFromClient(t *testing.T) {
	app := newFailingApp(arc.WithLogger(slog.New(slog.DiscardHandler)))

	cases := []struct{ method, target string }{
		{"GET", "/boom"},
		{"GET", "/fail"},
		{"GET", "/slow"},
		{"POST", "/_arc/action/explode"},
	}
	for _, c := range cases {
		rec := serveNDJSON(t, app, c.method, c.target)
		if strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s %s leaked an internal error: %s", c.method, c.target, rec.Body.String())
		}
	}

	if rec := serveNDJSON(t, app, "POST", "/_arc/action/explode"); rec.Code != http.StatusInternalServerError {
		t.Errorf("action panic: expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLoggerReceivesLoaderDeferredAndActionFailures(t *testing.T) {
	var logs bytes.Buffer
	app := newFailingApp(arc.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))

	serveNDJSON(t, app, "GET", "/boom")
	serveNDJSON(t, app, "GET", "/fail")
	serveNDJSON(t, app, "GET", "/slow")
	serveNDJSON(t, app, "POST", "/_arc/action/explode")

	got := logs.String()
	for _, want := range []string{
		"secret db password",
		"route=boom",
		"secret query failed",
		"route=fail",
		"secret upstream timeout",
		"secret action panic",
		"action=explode",
		"dev_test.go:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log is missing %q:\n%s", want, got)
		}
	}
}

func TestDevModeSendsLoaderFailureDetailsToClient(t *testing.T) {
	app := newFailingApp(
		arc.WithDevServer("http://localhost:5173", "src/main.tsx"),
		arc.WithLogger(slog.New(slog.DiscardHandler)),
	)

	rec := serveNDJSON(t, app, "GET", "/boom")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	var frame struct {
		Kind  string `json:"kind"`
		Error struct {
			Message  string `json:"message"`
			Route    string `json:"route"`
			Source   string `json:"source"`
			Location string `json:"location"`
			Stack    string `json:"stack"`
			Snippet  struct {
				Line  int      `json:"line"`
				First int      `json:"first"`
				Lines []string `json:"lines"`
			} `json:"snippet"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &frame); err != nil {
		t.Fatalf("invalid error frame: %v\nbody=%s", err, rec.Body.String())
	}
	if frame.Kind != "error" || frame.Error.Message != "panic: secret db password" || frame.Error.Route != "boom" {
		t.Fatalf("unexpected error frame: %+v", frame)
	}
	if !strings.Contains(frame.Error.Source, "dev_test.go:") {
		t.Errorf("expected source in dev_test.go, got %q", frame.Error.Source)
	}
	if !strings.Contains(frame.Error.Stack, "goroutine") {
		t.Errorf("expected a stack trace, got %q", frame.Error.Stack)
	}
	if !strings.Contains(frame.Error.Location, "dev_test.go:") || frame.Error.Location == frame.Error.Source {
		t.Errorf("expected the panic line in dev_test.go, distinct from the registration %q; got %q", frame.Error.Source, frame.Error.Location)
	}
	snippet := frame.Error.Snippet
	if len(snippet.Lines) != 5 || snippet.Line != snippet.First+2 || !strings.Contains(snippet.Lines[2], `panic("secret db password")`) {
		t.Errorf("expected 5 lines centred on the panic, got %+v", snippet)
	}

	html := httptest.NewRecorder()
	app.Handler().ServeHTTP(html, httptest.NewRequest("GET", "http://example.com/fail", nil))
	if html.Code != http.StatusInternalServerError || !strings.Contains(html.Body.String(), "secret query failed") {
		t.Errorf("expected dev HTML error page with the message, got %d:\n%s", html.Code, html.Body.String())
	}

	if rec := serveNDJSON(t, app, "GET", "/slow"); !strings.Contains(rec.Body.String(), `"error":"secret upstream timeout"`) {
		t.Errorf("expected deferred error message in dev, got %s", rec.Body.String())
	}
	if rec := serveNDJSON(t, app, "POST", "/_arc/action/explode"); !strings.Contains(rec.Body.String(), `"error":"panic: secret action panic"`) {
		t.Errorf("expected action panic message in dev, got %s", rec.Body.String())
	}
}

func TestDevManifestIsServedOnlyInDevMode(t *testing.T) {
	prod := newFailingApp()
	rec := httptest.NewRecorder()
	prod.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/_arc/dev/manifest", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("production manifest: expected 404, got %d", rec.Code)
	}

	dev := newFailingApp(arc.WithDevServer("http://localhost:5173", ""))
	rec = httptest.NewRecorder()
	dev.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/_arc/dev/manifest", nil))
	var manifest struct {
		Routes []struct {
			ID     string `json:"id"`
			Layout bool   `json:"layout"`
			Parent string `json:"parent"`
			GoType string `json:"goType"`
			Source string `json:"source"`
		} `json:"routes"`
		Actions []struct {
			Name         string          `json:"name"`
			Source       string          `json:"source"`
			InputExample json.RawMessage `json:"inputExample"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("invalid manifest: %v\nbody=%s", err, rec.Body.String())
	}
	if len(manifest.Routes) != 4 || manifest.Routes[0].ID != "root" || !manifest.Routes[0].Layout || manifest.Routes[0].GoType != "arc_test.rootData" {
		t.Fatalf("unexpected routes: %+v", manifest.Routes)
	}
	if manifest.Routes[1].Parent != "root" || !strings.Contains(manifest.Routes[1].Source, "dev_test.go:") {
		t.Errorf("unexpected boom route: %+v", manifest.Routes[1])
	}
	if len(manifest.Actions) != 1 || manifest.Actions[0].Name != "explode" || !strings.Contains(manifest.Actions[0].Source, "dev_test.go:") {
		t.Errorf("unexpected actions: %+v", manifest.Actions)
	}
	if string(manifest.Actions[0].InputExample) != "{}" {
		t.Errorf("expected input example {}, got %s", manifest.Actions[0].InputExample)
	}
}

func TestDevShellInstallsReactRefreshPreambleBeforeEntry(t *testing.T) {
	app := arc.New(arc.WithDevServer("http://localhost:5173", "src/main.tsx"))
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/", nil))
	body := rec.Body.String()

	preamble := strings.Index(body, "/@react-refresh")
	entry := strings.Index(body, `src="http://localhost:5173/src/main.tsx"`)
	if preamble == -1 || entry == -1 || preamble > entry {
		t.Fatalf("expected the React Refresh preamble before the entry module:\n%s", body)
	}
	if !strings.Contains(body, "__vite_plugin_react_preamble_installed__=true") {
		t.Errorf("preamble does not mark itself installed:\n%s", body)
	}
}

func TestInitPayloadIncludesPathParamsAndDevTimings(t *testing.T) {
	newApp := func(opts ...arc.Option) *arc.App {
		app := arc.New(opts...)
		arc.Page(app, "/projects/{id}/files/{path...}", "file", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
			return struct{}{}, nil
		})
		return app
	}

	rec := serveNDJSON(t, newApp(), "GET", "/projects/42/files/a/b.txt")
	if !strings.Contains(rec.Body.String(), `"params":{"id":"42","path":"a/b.txt"}`) {
		t.Errorf("expected path params in init frame, got %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"dev"`) {
		t.Errorf("production init frame must not carry dev data: %s", rec.Body.String())
	}

	rec = serveNDJSON(t, newApp(arc.WithDevServer("http://localhost:5173", "")), "GET", "/projects/42/files/a")
	if !strings.Contains(rec.Body.String(), `"timingMs":{"file":`) {
		t.Errorf("expected loader timings in dev init frame, got %s", rec.Body.String())
	}
}

func TestLogsOmitQueryStrings(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	serveNDJSON(t, newFailingApp(arc.WithLogger(logger)), "GET", "/fail?token=reset-secret-123")
	devApp := arc.New(arc.WithDevServer("http://localhost:5173", ""), arc.WithLogger(logger))
	arc.Page(devApp, "/ok", "ok", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	serveNDJSON(t, devApp, "GET", "/ok?token=reset-secret-456")

	got := logs.String()
	if strings.Contains(got, "reset-secret") {
		t.Fatalf("log contains a query string token:\n%s", got)
	}
	if !strings.Contains(got, "path=/fail") || !strings.Contains(got, "path=/ok") {
		t.Fatalf("log is missing the request paths:\n%s", got)
	}
}

func TestHeadKeepsItsDefaultJSONEncoding(t *testing.T) {
	b, err := json.Marshal(arc.Head{Title: "Home"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"Title":"Home","Description":"","Canonical":"","OGTitle":"","OGImage":""}`
	if string(b) != want {
		t.Fatalf("expected %s, got %s", want, b)
	}
}

func TestDevModeSendsDeferredFailureDetails(t *testing.T) {
	app := arc.New(arc.WithDevServer("http://localhost:5173", ""), arc.WithLogger(slog.New(slog.DiscardHandler)))
	arc.Page(app, "/d", "d", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"later": arc.Async(ctx, func(ctx context.Context) (string, error) { panic("nil map") }),
		}, nil
	})
	body := serveNDJSON(t, app, "GET", "/d").Body.String()
	for _, want := range []string{`"error":"panic: nil map"`, `"source":"`, `dev_test.go:`, `"stack":"goroutine`} {
		if !strings.Contains(body, want) {
			t.Errorf("defer frame is missing %q:\n%s", want, body)
		}
	}
}

func TestPayloadCarriesMetadataPerRoute(t *testing.T) {
	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Meta(func(struct{}) arc.Head { return arc.Head{Title: "Site", OGImage: "https://x/og.png"} }))
	arc.Page(app, "/a", "a", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	}, arc.Parent(root), arc.Meta(func(struct{}) arc.Head { return arc.Head{Title: "A"} }))

	body := serveNDJSON(t, app, "GET", "/a").Body.String()
	want := `"heads":{"a":{"title":"A"},"root":{"title":"Site","ogImage":"https://x/og.png"}}`
	if !strings.Contains(body, want) {
		t.Fatalf("expected %s in:\n%s", want, body)
	}
}

func TestRunWritesTypesWhenARCTypegenIsSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "arc.gen.ts")
	t.Setenv("ARC_TYPEGEN", path)
	app := arc.New()
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{}, nil
	})

	if err := app.Run("127.0.0.1:0"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"home": rootData;`) {
		t.Fatalf("unexpected generated types:\n%s", got)
	}
}

func TestDeferredFailureLogNamesRequestPathAndRoute(t *testing.T) {
	var logs bytes.Buffer
	app := newFailingApp(arc.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	serveNDJSON(t, app, "GET", "/slow?token=secret")

	got := logs.String()
	if !strings.Contains(got, "path=/slow route=slow") || strings.Contains(got, "token=secret") {
		t.Fatalf("expected path and route without the query in the deferred failure log:\n%s", got)
	}
}

func TestDevModeServesSameOriginModulesAndBuildGeneration(t *testing.T) {
	t.Setenv("ARC_DEV_GENERATION", "7")
	app := arc.New(arc.WithDevServer("/_arc/vite", "frontend/main.tsx"), arc.WithLogger(slog.New(slog.DiscardHandler)))
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	arc.Page(app, "/boom", "boom", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, errors.New("broken")
	})

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`src="/_arc/vite/@vite/client"`,
		`src="/_arc/vite/frontend/main.tsx"`,
		`"generation":"7"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in:\n%s", want, body)
		}
	}

	rec = httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/boom", nil))
	if !strings.Contains(rec.Body.String(), `var g="7"`) {
		t.Errorf("expected the error page to carry the build generation:\n%s", rec.Body.String())
	}
}

func TestDevShellAndDevErrorPageApplyCSPNonce(t *testing.T) {
	app := arc.New(
		arc.WithDevServer("http://localhost:5173", "src/main.tsx"),
		arc.WithLogger(slog.New(slog.DiscardHandler)),
		arc.WithCSPNonce(func(r *http.Request) string { return "dev-nonce" }),
	)
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	arc.Page(app, "/boom", "boom", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, errors.New("broken")
	})

	shellRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(shellRec, httptest.NewRequest("GET", "http://example.com/", nil))
	shell := shellRec.Body.String()
	for _, want := range []string{
		`<script nonce="dev-nonce" type="module">import RefreshRuntime`,
		`<script nonce="dev-nonce" type="module" src="http://localhost:5173/@vite/client"></script>`,
		`<script nonce="dev-nonce">window.__ARC_INIT__=`,
		`<script nonce="dev-nonce" type="module" src="http://localhost:5173/src/main.tsx"></script>`,
	} {
		if !strings.Contains(shell, want) {
			t.Errorf("dev shell missing %q:\n%s", want, shell)
		}
	}

	errRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(errRec, httptest.NewRequest("GET", "http://example.com/boom", nil))
	errHTML := errRec.Body.String()
	if !strings.Contains(errHTML, `<script nonce="dev-nonce">var g=`) {
		t.Errorf("dev error page script missing nonce:\n%s", errHTML)
	}
}
