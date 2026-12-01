package arc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const defaultMaxActionBytes int64 = 1 << 20 // 1 MiB

// App coordinates routes, loaders, actions, asset serving, and TypeScript generation.
type App struct {
	mux           *http.ServeMux
	pageMux       *http.ServeMux
	routes        []*Route
	routesByID    map[string]*Route
	actions       []registeredAction
	actionsByName map[string]registeredAction
	entryJS       string
	entryCSS      []string
	devServerURL  string
	devEntry      string
	// devGeneration identifies the `arc dev` build that runs this process.
	devGeneration  string
	maxActionBytes int64
	csrf           *http.CrossOriginProtection
	logger         *slog.Logger
}

// Option configures an App instance.
type Option func(*App)

// WithEntry sets explicit client entry script and optional CSS paths.
func WithEntry(jsPath string, cssPaths ...string) Option {
	return func(a *App) {
		a.entryJS = jsPath
		a.entryCSS = append([]string(nil), cssPaths...)
	}
}

// WithMaxActionBytes limits the request body size accepted by action endpoints.
func WithMaxActionBytes(limit int64) Option {
	return func(a *App) {
		if limit > 0 {
			a.maxActionBytes = limit
		}
	}
}

// WithLogger sets the logger that receives loader, deferred value, and action
// failures. The default is slog.Default().
func WithLogger(logger *slog.Logger) Option {
	return func(a *App) {
		if logger != nil {
			a.logger = logger
		}
	}
}

// New constructs an App using Go's standard ServeMux and CrossOriginProtection.
func New(opts ...Option) *App {
	a := &App{
		mux:            http.NewServeMux(),
		pageMux:        http.NewServeMux(),
		routesByID:     make(map[string]*Route),
		actionsByName:  make(map[string]registeredAction),
		entryJS:        "/assets/entry.js",
		devEntry:       "src/main.tsx",
		maxActionBytes: defaultMaxActionBytes,
		csrf:           http.NewCrossOriginProtection(),
		logger:         slog.Default(),
	}
	a.mux.HandleFunc("POST /_arc/action/{name}", a.handleAction)
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Handler returns the root http.Handler protected by Go's CrossOriginProtection.
func (a *App) Handler() http.Handler {
	return a.csrf.Handler(a.mux)
}

// Handle registers an additional standard http.Handler on the underlying ServeMux.
func (a *App) Handle(pattern string, h http.Handler) {
	a.mux.Handle(pattern, h)
}

var shellTmpl = template.Must(template.New("arc-shell").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  {{- if .Head.Title}}
  <title>{{.Head.Title}}</title>
  {{- end}}
  {{- if .Head.Description}}
  <meta name="description" content="{{.Head.Description}}">
  {{- end}}
  {{- if .Head.Canonical}}
  <link rel="canonical" href="{{.Head.Canonical}}">
  {{- end}}
  {{- if .Head.OGTitle}}
  <meta property="og:title" content="{{.Head.OGTitle}}">
  {{- end}}
  {{- if .Head.OGImage}}
  <meta property="og:image" content="{{.Head.OGImage}}">
  {{- end}}
  {{- range .CSS}}
  <link rel="stylesheet" href="{{.}}">
  {{- end}}
  {{- if .DevOrigin}}
  <script type="module">import RefreshRuntime from "{{.DevOrigin}}/@react-refresh";RefreshRuntime.injectIntoGlobalHook(window);window.$RefreshReg$=()=>{};window.$RefreshSig$=()=>(type)=>type;window.__vite_plugin_react_preamble_installed__=true;</script>
  <script type="module" src="{{.DevOrigin}}/@vite/client"></script>
  {{- else if .EntryJS}}
  <link rel="modulepreload" href="{{.EntryJS}}">
  {{- end}}
</head>
<body>
  <div id="root"></div>
  <script>window.__ARC_INIT__={{.InitJSON}};window.__ARC_DEFER__=[];window.__ARC_PUSH__=function(f){window.__ARC_DEFER__.push(f)};</script>
  {{- if .EntryJS}}
  <script type="module" src="{{.EntryJS}}"></script>
  {{- end}}
`))

func safeScriptJSON(v any) (template.JS, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	// encoding/json escapes <, >, and &; escape JS line separators as well.
	s := strings.ReplaceAll(string(b), "\u2028", `\u2028`)
	s = strings.ReplaceAll(s, "\u2029", `\u2029`)
	return template.JS(s), nil
}

func wantsNDJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/x-ndjson")
}

func parseLoadedHeader(raw string) map[string]bool {
	skip := make(map[string]bool)
	for id := range strings.SplitSeq(raw, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			skip[id] = true
		}
	}
	return skip
}

func (a *App) servePage(w http.ResponseWriter, r *http.Request, leaf *Route) {
	start := time.Now()
	isNDJSON := wantsNDJSON(r)
	var skip map[string]bool
	if isNDJSON {
		skip = parseLoadedHeader(r.Header.Get("X-Arc-Loaded"))
	}

	stream, sctx := a.newDeferStream(r)
	defer stream.cancel()

	res, err := runChain(sctx, r, leaf, skip)
	if err != nil {
		stream.abort()
		var redir *RedirectError
		if errors.As(err, &redir) {
			target, ok := sanitizeRelativePath(redir.URL)
			if !ok {
				http.Error(w, "invalid redirect target", http.StatusBadRequest)
				return
			}
			if isNDJSON {
				w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"kind":     "redirect",
					"location": target,
				})
				return
			}
			http.Redirect(w, r, target, redir.Code)
			return
		}
		a.writeLoaderError(w, r, isNDJSON, err)
		return
	}
	stream.closeWhenDone()

	if a.devMode() {
		a.logger.Info("arc: page", "method", r.Method, "path", r.URL.Path, "ndjson", isNDJSON,
			"loaders", time.Since(start), "timing_ms", res.timingMS)
	}
	if isNDJSON {
		a.writeNDJSONRoute(w, r, stream, res)
		return
	}
	a.writeHTMLRoute(w, r, stream, res)
}

func (a *App) serveRevalidatedPage(w http.ResponseWriter, r *http.Request, leaf *Route) {
	stream, sctx := a.newDeferStream(r)
	defer stream.cancel()

	res, err := runChain(sctx, r, leaf, nil)
	if err != nil {
		stream.abort()
		var redir *RedirectError
		if errors.As(err, &redir) {
			if target, ok := sanitizeRelativePath(redir.URL); ok {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"kind":     "redirect",
					"location": target,
				})
				_ = http.NewResponseController(w).Flush()
			}
			return
		}
		f := a.logFailure("arc: loader failed", r, err)
		if a.devMode() {
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": "error", "error": withSnippet(f)})
			_ = http.NewResponseController(w).Flush()
		}
		return
	}
	stream.closeWhenDone()

	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	if err := enc.Encode(a.initPayload(r, res, true)); err != nil {
		return
	}
	_ = rc.Flush()
	streamNDJSONDefers(r.Context(), w, rc, enc, stream)
}

// headPayload is the client encoding of Head. Head itself keeps the default
// encoding that apps may already depend on.
type headPayload struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Canonical   string `json:"canonical,omitempty"`
	OGTitle     string `json:"ogTitle,omitempty"`
	OGImage     string `json:"ogImage,omitempty"`
}

func headPayloads(heads map[string]Head) map[string]headPayload {
	out := make(map[string]headPayload, len(heads))
	for id, h := range heads {
		out[id] = headPayload(h)
	}
	return out
}

// initPayload builds the route state the client mounts. NDJSON frames carry
// kind and title; the inline HTML payload does not, because Go renders <head>.
func (a *App) initPayload(r *http.Request, res chainResult, frame bool) map[string]any {
	p := map[string]any{
		"url":     r.URL.RequestURI(),
		"chain":   res.chainIDs,
		"matches": res.matches,
		"params":  res.params,
		// Per-route metadata lets the client update <head> on soft navigation,
		// including fields from layouts that the request did not reload.
		"heads": headPayloads(res.heads),
	}
	if frame {
		p["kind"] = "init"
		p["title"] = res.head.Title
	}
	if a.devMode() {
		p["dev"] = map[string]any{
			"timingMs":   res.timingMS,
			"viteOrigin": a.devServerURL,
			"generation": a.devGeneration,
		}
	}
	return p
}

func (a *App) writeNDJSONRoute(w http.ResponseWriter, r *http.Request, stream *deferStream, res chainResult) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	enc := json.NewEncoder(w)
	if err := enc.Encode(a.initPayload(r, res, true)); err != nil {
		return
	}
	_ = rc.Flush()
	streamNDJSONDefers(r.Context(), w, rc, enc, stream)
}

func streamNDJSONDefers(ctx context.Context, w http.ResponseWriter, rc *http.ResponseController, enc *json.Encoder, stream *deferStream) {
	for {
		select {
		case <-ctx.Done():
			return
		case frame, ok := <-stream.frames:
			if !ok {
				return
			}
			if err := enc.Encode(frame); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (a *App) writeHTMLRoute(w http.ResponseWriter, r *http.Request, stream *deferStream, res chainResult) {
	initJSON, err := safeScriptJSON(a.initPayload(r, res, false))
	if err != nil {
		stream.abort()
		http.Error(w, "failed to serialize loader state", http.StatusInternalServerError)
		return
	}

	// Emit modulepreload on 200 OK rather than 103 Early Hints so httptest.ResponseRecorder works cleanly.
	if !a.devMode() && a.entryJS != "" {
		w.Header().Add("Link", fmt.Sprintf("<%s>; rel=modulepreload", a.entryJS))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if err := shellTmpl.Execute(w, map[string]any{
		"Head":      res.head,
		"EntryJS":   a.entryJS,
		"CSS":       a.entryCSS,
		"DevOrigin": a.devServerURL,
		"InitJSON":  initJSON,
	}); err != nil {
		return
	}
	_ = rc.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case frame, ok := <-stream.frames:
			if !ok {
				_, _ = io.WriteString(w, "</body></html>")
				_ = rc.Flush()
				return
			}
			chunkJSON, err := safeScriptJSON(frame)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "<script>__ARC_PUSH__(%s)</script>\n", chunkJSON); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}
