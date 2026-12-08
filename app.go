package arc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const defaultMaxActionBytes int64 = 1 << 20 // 1 MiB

// App coordinates routes, loaders, actions, asset serving, and TypeScript generation.
type App struct {
	mux              *http.ServeMux
	pageMux          *http.ServeMux
	routes           []*Route
	routesByID       map[string]*Route
	notFoundRoute    *Route
	actions          []registeredAction
	actionsByName    map[string]registeredAction
	queries          []registeredQuery
	queriesByName    map[string]registeredQuery
	middleware       []func(http.Handler) http.Handler
	actionMiddleware []func(http.Handler) http.Handler
	queryMiddleware  []func(http.Handler) http.Handler
	cspNonce         func(*http.Request) string
	entryJS          string
	entryCSS         []string
	assetsConfigured bool
	publicFS         fs.FS
	publicFiles      map[string]publicFile
	devServerURL     string
	devEntry         string
	// devGeneration identifies the `arc dev` build that runs this process.
	devGeneration   string
	maxActionBytes  int64
	shutdownTimeout time.Duration
	csrf            *http.CrossOriginProtection
	logger          *slog.Logger
	hooks           Hooks
	after           *afterTracker
}

// Option configures an App instance.
type Option func(*App)

// WithEntry sets explicit client entry script and optional CSS paths.
func WithEntry(jsPath string, cssPaths ...string) Option {
	return func(a *App) {
		a.entryJS = jsPath
		a.entryCSS = append([]string(nil), cssPaths...)
		a.assetsConfigured = true
	}
}

// WithMiddleware attaches standard net/http middleware that runs inside
// CrossOriginProtection for every request handled by App (pages, NotFoundPage,
// actions, static assets, and custom Handle routes).
func WithMiddleware(mw ...func(http.Handler) http.Handler) Option {
	return func(a *App) {
		for _, fn := range mw {
			if fn != nil {
				a.middleware = append(a.middleware, fn)
			}
		}
	}
}

// WithTrustedOrigins registers cross-origin origins allowed by Go's
// CrossOriginProtection (each formatted as "scheme://host[:port]").
// Invalid origins panic at startup.
func WithTrustedOrigins(origins ...string) Option {
	return func(a *App) {
		for _, origin := range origins {
			if err := a.csrf.AddTrustedOrigin(origin); err != nil {
				panic(fmt.Sprintf("arc: invalid trusted origin %q: %v", origin, err))
			}
		}
	}
}

// WithCSPNonce configures a per-request Content-Security-Policy nonce source.
// When fn returns a non-empty nonce, arc adds an escaped nonce attribute to
// every script tag it renders (shell, streamed deferred chunks, and dev error pages).
func WithCSPNonce(fn func(*http.Request) string) Option {
	return func(a *App) {
		a.cspNonce = fn
	}
}

// WithActionMiddleware attaches standard net/http middleware that runs before
// every registered action handler (and before any per-action ActionUse middleware).
func WithActionMiddleware(mw ...func(http.Handler) http.Handler) Option {
	return func(a *App) {
		for _, fn := range mw {
			if fn != nil {
				a.actionMiddleware = append(a.actionMiddleware, fn)
			}
		}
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
		mux:             http.NewServeMux(),
		pageMux:         http.NewServeMux(),
		routesByID:      make(map[string]*Route),
		actionsByName:   make(map[string]registeredAction),
		queriesByName:   make(map[string]registeredQuery),
		entryJS:         "/assets/entry.js",
		devEntry:        "src/main.tsx",
		maxActionBytes:  defaultMaxActionBytes,
		shutdownTimeout: defaultShutdownTimeout,
		csrf:            http.NewCrossOriginProtection(),
		logger:          slog.Default(),
		after:           newAfterTracker(),
	}
	a.mux.HandleFunc("POST /_arc/action/{name}", a.handleAction)
	a.mux.HandleFunc("GET /_arc/query/{name}", a.handleQuery)
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Handler returns the root http.Handler protected by Go's CrossOriginProtection.
func (a *App) Handler() http.Handler {
	var root http.Handler = a.mux
	if a.notFoundRoute != nil || len(a.publicFiles) > 0 {
		var notFoundHandler http.Handler
		if a.notFoundRoute != nil {
			notFoundHandler = a.pageHandler(a.notFoundRoute, http.StatusNotFound)
		}
		root = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h, pattern := a.mux.Handler(r)
			if pattern != "" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
				a.mux.ServeHTTP(w, r)
				return
			}
			probe := &responseProbe{header: make(http.Header)}
			h.ServeHTTP(probe, r)
			if probe.code == http.StatusNotFound {
				if strings.Count(r.URL.EscapedPath(), "/") == strings.Count(r.URL.Path, "/") {
					if pf, ok := a.publicFiles[r.URL.Path]; ok {
						a.servePublicFile(w, r, pf)
						return
					}
				}
				if notFoundHandler != nil {
					notFoundHandler.ServeHTTP(w, r)
					return
				}
			}
			for k, vals := range probe.header {
				w.Header()[k] = append([]string(nil), vals...)
			}
			if probe.code != 0 {
				w.WriteHeader(probe.code)
			}
			if r.Method != http.MethodHead && probe.body.Len() > 0 {
				_, _ = w.Write(probe.body.Bytes())
			}
		})
	}
	if len(a.middleware) > 0 {
		root = wrapMiddleware(root, a.middleware)
	}
	inner := root
	root = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := newAfterQueue(a, r.URL.Path)
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), afterQueueKey{}, q)))
		q.flush()
	})
	return a.csrf.Handler(root)
}

func (a *App) requestNonce(r *http.Request) string {
	if a.cspNonce == nil {
		return ""
	}
	return a.cspNonce(r)
}

type responseProbe struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (p *responseProbe) Header() http.Header { return p.header }
func (p *responseProbe) WriteHeader(code int) {
	if p.code == 0 {
		p.code = code
	}
}
func (p *responseProbe) Write(b []byte) (int, error) {
	if p.code == 0 {
		p.code = http.StatusOK
	}
	return p.body.Write(b)
}

// ndjsonRedirectWriter intercepts middleware 3xx redirects on soft-nav requests
// and emits an NDJSON redirect frame instead of an opaque fetch redirect.
type ndjsonRedirectWriter struct {
	w           http.ResponseWriter
	passed      bool
	intercepted bool
	wroteHeader bool
}

func (n *ndjsonRedirectWriter) Header() http.Header         { return n.w.Header() }
func (n *ndjsonRedirectWriter) Unwrap() http.ResponseWriter { return n.w }

func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func (n *ndjsonRedirectWriter) WriteHeader(code int) {
	if n.passed {
		n.w.WriteHeader(code)
		return
	}
	if n.wroteHeader {
		return
	}
	n.wroteHeader = true
	if isRedirectStatus(code) {
		loc := n.w.Header().Get("Location")
		n.w.Header().Del("Location")
		n.intercepted = true
		target, ok := sanitizeRelativePath(loc)
		if !ok {
			http.Error(n.w, "invalid redirect target", http.StatusBadRequest)
			return
		}
		n.w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		n.w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(n.w).Encode(map[string]any{
			"kind":     "redirect",
			"location": target,
		})
		return
	}
	n.w.WriteHeader(code)
}

func (n *ndjsonRedirectWriter) Write(p []byte) (int, error) {
	if n.passed {
		return n.w.Write(p)
	}
	if n.intercepted {
		return len(p), nil
	}
	if !n.wroteHeader {
		n.wroteHeader = true
	}
	return n.w.Write(p)
}

// revalResponseWriter captures middleware short-circuits during single-round-trip
// action revalidation and writes an NDJSON frame onto the already-open stream.
type revalResponseWriter struct {
	w      http.ResponseWriter
	header http.Header
	status int
	body   bytes.Buffer
	passed bool
}

func (rw *revalResponseWriter) Header() http.Header {
	if rw.passed {
		return rw.w.Header()
	}
	return rw.header
}

func (rw *revalResponseWriter) Unwrap() http.ResponseWriter { return rw.w }

func (rw *revalResponseWriter) WriteHeader(code int) {
	if rw.passed {
		rw.w.WriteHeader(code)
		return
	}
	if rw.status == 0 {
		rw.status = code
	}
}

func (rw *revalResponseWriter) Write(p []byte) (int, error) {
	if rw.passed {
		return rw.w.Write(p)
	}
	if rw.status == 0 {
		rw.status = http.StatusOK
	}
	if rw.body.Len() < 4096 {
		remain := 4096 - rw.body.Len()
		chunk := p
		if len(chunk) > remain {
			chunk = chunk[:remain]
		}
		_, _ = rw.body.Write(chunk)
	}
	return len(p), nil
}

func (rw *revalResponseWriter) finish() {
	if rw.passed {
		return
	}
	enc := json.NewEncoder(rw.w)
	rc := http.NewResponseController(rw.w)
	if isRedirectStatus(rw.status) {
		if target, ok := sanitizeRelativePath(rw.header.Get("Location")); ok {
			_ = enc.Encode(map[string]any{
				"kind":     "redirect",
				"location": target,
			})
			_ = rc.Flush()
		}
		return
	}
	if rw.status >= 400 {
		msg := strings.TrimSpace(rw.body.String())
		if msg == "" {
			msg = http.StatusText(rw.status)
		}
		_ = enc.Encode(map[string]any{
			"kind": "error",
			"error": map[string]any{
				"status":  rw.status,
				"message": msg,
			},
		})
		_ = rc.Flush()
	}
}

func (a *App) pageHandler(rt *Route, status int) http.Handler {
	mw := rt.chainMiddleware()
	if len(mw) == 0 {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a.servePageWithStatus(w, r, rt, status)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !wantsNDJSON(r) {
			wrapped := wrapMiddleware(http.HandlerFunc(func(innerW http.ResponseWriter, r *http.Request) {
				a.servePageWithStatus(innerW, r, rt, status)
			}), mw)
			wrapped.ServeHTTP(w, r)
			return
		}
		nw := &ndjsonRedirectWriter{w: w}
		wrapped := wrapMiddleware(http.HandlerFunc(func(innerW http.ResponseWriter, r *http.Request) {
			nw.passed = true
			a.servePageWithStatus(innerW, r, rt, status)
		}), mw)
		wrapped.ServeHTTP(nw, r)
	})
}

func (a *App) revalHandler(rt *Route) http.Handler {
	mw := rt.chainMiddleware()
	if len(mw) == 0 {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a.serveRevalidatedPage(w, r, rt)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &revalResponseWriter{w: w, header: make(http.Header)}
		wrapped := wrapMiddleware(http.HandlerFunc(func(innerW http.ResponseWriter, r *http.Request) {
			rw.passed = true
			a.serveRevalidatedPage(innerW, r, rt)
		}), mw)
		wrapped.ServeHTTP(rw, r)
		rw.finish()
	})
}

// Handle registers an additional standard http.Handler on the underlying ServeMux.
func (a *App) Handle(pattern string, h http.Handler) {
	a.mux.Handle(pattern, h)
}

var shellTmpl = template.Must(template.New("arc-shell").Parse(`<!doctype html>
<html lang="{{.Lang}}"{{- if .Head.Dir}} dir="{{.Head.Dir}}"{{- end}}{{- if .Head.HTMLClass}} class="{{.Head.HTMLClass}}"{{- end}}>
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  {{- if .Head.Title}}
  <title>{{.Head.Title}}</title>
  {{- end}}
  {{- if .Head.Description}}
  <meta name="description" content="{{.Head.Description}}">
  {{- end}}
  {{- if .Head.Robots}}
  <meta name="robots" content="{{.Head.Robots}}">
  {{- end}}
  {{- if .Head.Canonical}}
  <link rel="canonical" href="{{.Head.Canonical}}">
  {{- end}}
  {{- if .Head.OGTitle}}
  <meta property="og:title" content="{{.Head.OGTitle}}">
  {{- end}}
  {{- if .Head.OGDescription}}
  <meta property="og:description" content="{{.Head.OGDescription}}">
  {{- end}}
  {{- if .Head.OGType}}
  <meta property="og:type" content="{{.Head.OGType}}">
  {{- end}}
  {{- if .Head.OGURL}}
  <meta property="og:url" content="{{.Head.OGURL}}">
  {{- end}}
  {{- if .Head.OGImage}}
  <meta property="og:image" content="{{.Head.OGImage}}">
  {{- end}}
  {{- if .Head.TwitterCard}}
  <meta name="twitter:card" content="{{.Head.TwitterCard}}">
  {{- end}}
  {{- range .Head.Meta}}
  {{- if or .Name .Property}}
  <meta data-arc-head="1"{{- if .Name}} name="{{.Name}}"{{- end}}{{- if .Property}} property="{{.Property}}"{{- end}} content="{{.Content}}">
  {{- end}}
  {{- end}}
  {{- range .Head.Links}}
  {{- if and .Rel .Href}}
  <link data-arc-head="1" rel="{{.Rel}}" href="{{.Href}}"{{- if .Type}} type="{{.Type}}"{{- end}}{{- if .Sizes}} sizes="{{.Sizes}}"{{- end}}{{- if .Media}} media="{{.Media}}"{{- end}}{{- if .As}} as="{{.As}}"{{- end}}{{- if .CrossOrigin}} crossorigin="{{.CrossOrigin}}"{{- end}}>
  {{- end}}
  {{- end}}
  {{- if .JSONLD}}
  <script data-arc-head="1"{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}} type="application/ld+json">{{.JSONLD}}</script>
  {{- end}}
  {{- range .CSS}}
  <link rel="stylesheet" href="{{.}}">
  {{- end}}
  {{- if .DevOrigin}}
  <script{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}} type="module">import RefreshRuntime from "{{.DevOrigin}}/@react-refresh";RefreshRuntime.injectIntoGlobalHook(window);window.$RefreshReg$=()=>{};window.$RefreshSig$=()=>(type)=>type;window.__vite_plugin_react_preamble_installed__=true;</script>
  <script{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}} type="module" src="{{.DevOrigin}}/@vite/client"></script>
  {{- else if .EntryJS}}
  <link rel="modulepreload" href="{{.EntryJS}}">
  {{- end}}
</head>
<body>
  <div id="root"></div>
  <script{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}}>window.__ARC_INIT__={{.InitJSON}};window.__ARC_DEFER__=[];window.__ARC_PUSH__=function(f){window.__ARC_DEFER__.push(f)};</script>
  {{- if .EntryJS}}
  <script{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}} type="module" src="{{.EntryJS}}"></script>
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

func parseLoadedHeader(raw string) map[string]loadedEntry {
	loaded := make(map[string]loadedEntry)
	for token := range strings.SplitSeq(raw, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		id, key, hasColon := strings.Cut(token, ":")
		id = strings.TrimSpace(id)
		if id != "" {
			loaded[id] = loadedEntry{hasKey: hasColon, key: key}
		}
	}
	return loaded
}

func parseOnlyHeader(raw string) map[string]bool {
	var only map[string]bool
	for token := range strings.SplitSeq(raw, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if only == nil {
			only = make(map[string]bool)
		}
		only[token] = true
	}
	return only
}

func (a *App) servePageWithStatus(w http.ResponseWriter, r *http.Request, leaf *Route, status int) {
	start := time.Now()
	isNDJSON := wantsNDJSON(r)
	var loaded map[string]loadedEntry
	var only map[string]bool
	if isNDJSON {
		loaded = parseLoadedHeader(r.Header.Get("X-Arc-Loaded"))
		only = parseOnlyHeader(r.Header.Get("X-Arc-Only"))
	}

	stream, sctx := a.newDeferStream(r)
	defer stream.cancel()

	res, err := a.runChain(sctx, r, leaf, loaded, only, stream)
	if err != nil {
		var redir *RedirectError
		if errors.As(err, &redir) {
			stream.abort()
			target, ok := sanitizeRelativePath(redir.URL)
			if !ok {
				http.Error(w, "invalid redirect target", http.StatusBadRequest)
				return
			}
			res.response.apply(w.Header())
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
		a.writeLoaderError(w, r, isNDJSON, stream, res, err)
		return
	}
	stream.closeWhenDone()
	if status < http.StatusBadRequest {
		res.response.applyPage(w.Header())
	} else {
		res.response.apply(w.Header())
	}

	if a.devMode() {
		a.logger.Info("arc: page", "method", r.Method, "path", r.URL.Path, "ndjson", isNDJSON,
			"loaders", time.Since(start), "timing_ms", res.timingMS)
	}
	if isNDJSON {
		a.writeNDJSONRoute(w, r, stream, res, status)
		return
	}
	a.writeHTMLRoute(w, r, stream, res, status, nil)
}

func (a *App) serveRevalidatedPage(w http.ResponseWriter, r *http.Request, leaf *Route) {
	stream, sctx := a.newDeferStream(r)
	defer stream.cancel()

	only := parseOnlyHeader(r.Header.Get("X-Arc-Only"))
	res, err := a.runChain(sctx, r, leaf, nil, only, stream)
	if err != nil {
		var redir *RedirectError
		if errors.As(err, &redir) {
			stream.abort()
			if target, ok := sanitizeRelativePath(redir.URL); ok {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"kind":     "redirect",
					"location": target,
				})
				_ = http.NewResponseController(w).Flush()
			}
			return
		}
		var statusErr *StatusError
		if errors.As(err, &statusErr) {
			stream.closeWhenDone()
			rc := http.NewResponseController(w)
			enc := json.NewEncoder(w)
			frame := a.errorFramePayload(r, res, statusErr.Status, a.statusErrorPayload(err, statusErr))
			if err := enc.Encode(frame); err != nil {
				return
			}
			_ = rc.Flush()
			streamNDJSONDefers(r.Context(), w, rc, enc, stream)
			return
		}
		stream.abort()
		f := a.logFailure("arc: loader failed", r, err)
		if a.devMode() {
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": "error", "error": withSnippet(f)})
			_ = http.NewResponseController(w).Flush()
		} else {
			_ = json.NewEncoder(w).Encode(a.errorFramePayload(r, res, http.StatusInternalServerError, map[string]any{
				"status":  http.StatusInternalServerError,
				"message": "loader error",
				"route":   f.Route,
			}))
			_ = http.NewResponseController(w).Flush()
		}
		return
	}
	stream.closeWhenDone()

	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	if err := enc.Encode(a.initPayload(r, res, true, nil)); err != nil {
		return
	}
	_ = rc.Flush()
	streamNDJSONDefers(r.Context(), w, rc, enc, stream)
}

// headPayload is the client encoding of Head. Head itself keeps the default
// encoding that apps may already depend on.
type headPayload struct {
	Title         string     `json:"title,omitempty"`
	TitleTemplate string     `json:"titleTemplate,omitempty"`
	Description   string     `json:"description,omitempty"`
	Canonical     string     `json:"canonical,omitempty"`
	Robots        string     `json:"robots,omitempty"`
	OGTitle       string     `json:"ogTitle,omitempty"`
	OGDescription string     `json:"ogDescription,omitempty"`
	OGType        string     `json:"ogType,omitempty"`
	OGURL         string     `json:"ogUrl,omitempty"`
	OGImage       string     `json:"ogImage,omitempty"`
	TwitterCard   string     `json:"twitterCard,omitempty"`
	Lang          string     `json:"lang,omitempty"`
	Dir           string     `json:"dir,omitempty"`
	HTMLClass     string     `json:"htmlClass,omitempty"`
	Meta          []HeadTag  `json:"meta,omitempty"`
	Links         []HeadLink `json:"links,omitempty"`
	JSONLD        any        `json:"jsonLd,omitempty"`
}

func headPayloads(heads map[string]Head) map[string]headPayload {
	out := make(map[string]headPayload, len(heads))
	for id, h := range heads {
		var jsonLD any
		if hasJSONLD(h.JSONLD) {
			jsonLD = h.JSONLD
		}
		out[id] = headPayload{
			Title:         h.Title,
			TitleTemplate: h.TitleTemplate,
			Description:   h.Description,
			Canonical:     h.Canonical,
			Robots:        h.Robots,
			OGTitle:       h.OGTitle,
			OGDescription: h.OGDescription,
			OGType:        h.OGType,
			OGURL:         h.OGURL,
			OGImage:       h.OGImage,
			TwitterCard:   h.TwitterCard,
			Lang:          h.Lang,
			Dir:           h.Dir,
			HTMLClass:     h.HTMLClass,
			Meta:          h.Meta,
			Links:         h.Links,
			JSONLD:        jsonLD,
		}
	}
	return out
}

// initPayload builds the route state the client mounts. NDJSON frames carry
// kind and title; the inline HTML payload does not, because Go renders <head>.
func (a *App) initPayload(r *http.Request, res chainResult, frame bool, routeErr any) map[string]any {
	p := map[string]any{
		"url":     r.URL.RequestURI(),
		"chain":   res.chainIDs,
		"matches": res.matches,
		"params":  res.params,
		// Per-route metadata lets the client update <head> on soft navigation,
		// including fields from layouts that the request did not reload.
		"heads": headPayloads(res.heads),
	}
	if len(res.layoutKeys) > 0 {
		p["layoutKeys"] = res.layoutKeys
	}
	if frame {
		p["kind"] = "init"
		p["title"] = res.head.Title
	}
	if routeErr != nil {
		p["error"] = routeErr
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

func (a *App) errorFramePayload(r *http.Request, res chainResult, status int, routeErr any) map[string]any {
	p := a.initPayload(r, res, false, routeErr)
	p["kind"] = "error"
	if res.head.Title != "" {
		p["title"] = res.head.Title
	} else if status != 0 {
		p["title"] = fmt.Sprintf("%d %s", status, http.StatusText(status))
	}
	return p
}

func (a *App) writeNDJSONRoute(w http.ResponseWriter, r *http.Request, stream *deferStream, res chainResult, status int) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	if status != http.StatusOK && status != 0 {
		w.WriteHeader(status)
	}
	enc := json.NewEncoder(w)
	if err := enc.Encode(a.initPayload(r, res, true, nil)); err != nil {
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
			if !stream.allowFrame(frame) {
				continue
			}
			if err := enc.Encode(frame); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (a *App) pagePatterns() map[string]string {
	var patterns map[string]string
	for _, rt := range a.routes {
		if rt.IsLayout || rt.Pattern == "" {
			continue
		}
		if patterns == nil {
			patterns = make(map[string]string)
		}
		patterns[rt.ID] = rt.Pattern
	}
	return patterns
}

func (a *App) writeHTMLRoute(w http.ResponseWriter, r *http.Request, stream *deferStream, res chainResult, status int, routeErr any) {
	if status == 0 {
		status = http.StatusOK
	}
	payload := a.initPayload(r, res, false, routeErr)
	if patterns := a.pagePatterns(); len(patterns) > 0 {
		payload["patterns"] = patterns
	}
	initJSON, err := safeScriptJSON(payload)
	if err != nil {
		stream.abort()
		http.Error(w, "failed to serialize loader state", http.StatusInternalServerError)
		return
	}

	head := res.head
	if routeErr != nil && head.Title == "" {
		head.Title = fmt.Sprintf("%d %s", status, http.StatusText(status))
	}
	var jsonLD template.JS
	if hasJSONLD(head.JSONLD) {
		jsonLD, err = safeScriptJSON(head.JSONLD)
		if err != nil {
			stream.abort()
			http.Error(w, "failed to serialize head metadata", http.StatusInternalServerError)
			return
		}
		if strings.TrimSpace(string(jsonLD)) == "null" {
			jsonLD = ""
		}
	}
	lang := head.Lang
	if lang == "" {
		lang = "en"
	}

	// Emit modulepreload on 200 OK rather than 103 Early Hints so httptest.ResponseRecorder works cleanly.
	if status == http.StatusOK && !a.devMode() && a.entryJS != "" {
		w.Header().Add("Link", fmt.Sprintf("<%s>; rel=modulepreload", a.entryJS))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)

	nonce := a.requestNonce(r)
	rc := http.NewResponseController(w)
	if err := shellTmpl.Execute(w, map[string]any{
		"Head":      head,
		"Lang":      lang,
		"JSONLD":    jsonLD,
		"EntryJS":   a.entryJS,
		"CSS":       a.entryCSS,
		"DevOrigin": a.devServerURL,
		"InitJSON":  initJSON,
		"Nonce":     nonce,
	}); err != nil {
		return
	}
	_ = rc.Flush()

	escapedNonce := template.HTMLEscapeString(nonce)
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
			if !stream.allowFrame(frame) {
				continue
			}
			chunkJSON, err := safeScriptJSON(frame)
			if err != nil {
				continue
			}
			var writeErr error
			if escapedNonce != "" {
				_, writeErr = fmt.Fprintf(w, "<script nonce=\"%s\">__ARC_PUSH__(%s)</script>\n", escapedNonce, chunkJSON)
			} else {
				_, writeErr = fmt.Fprintf(w, "<script>__ARC_PUSH__(%s)</script>\n", chunkJSON)
			}
			if writeErr != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}
