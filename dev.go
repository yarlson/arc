package arc

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
)

// devMode reports whether WithDevServer is set. Only dev mode sends error
// details, stack traces, timings, and the route manifest to the browser.
func (a *App) devMode() bool {
	return a.devServerURL != ""
}

// failure describes a failed loader, action, or deferred value for logs and
// for the dev error overlay.
type failure struct {
	Message string `json:"message"`
	Route   string `json:"route,omitempty"`
	Action  string `json:"action,omitempty"`
	Query   string `json:"query,omitempty"`
	// Source is where the route, action, query, or deferred value was registered.
	Source string `json:"source,omitempty"`
	// Location is the line that panicked, if the failure is a panic.
	Location string         `json:"location,omitempty"`
	Stack    string         `json:"stack,omitempty"`
	Snippet  *sourceSnippet `json:"snippet,omitempty"`
}

// sourceSnippet holds the lines around the failing line of a Go source file.
type sourceSnippet struct {
	File  string   `json:"file"`
	Line  int      `json:"line"`
	First int      `json:"first"`
	Lines []string `json:"lines"`
}

const snippetContext = 2

// withSnippet adds the source lines around the panic location, or else around
// the registration. Only dev mode calls it: it reads files from disk.
func withSnippet(f failure) failure {
	loc := f.Location
	if loc == "" {
		loc = f.Source
	}
	sep := strings.LastIndexByte(loc, ':')
	if sep < 0 {
		return f
	}
	file := loc[:sep]
	line, err := strconv.Atoi(loc[sep+1:])
	if err != nil || line < 1 {
		return f
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return f
	}
	lines := strings.Split(string(data), "\n")
	if line > len(lines) {
		return f
	}
	first := max(1, line-snippetContext)
	last := min(len(lines), line+snippetContext)
	f.Snippet = &sourceSnippet{File: file, Line: line, First: first, Lines: lines[first-1 : last]}
	return f
}

// panicSite returns "file:line" of the first frame in a debug.Stack trace
// that belongs to neither the Go runtime nor this package: the code that panicked.
func panicSite(stack []byte) string {
	lines := strings.Split(string(stack), "\n")
	for i := 1; i+1 < len(lines); i++ {
		fn := lines[i]
		loc := strings.TrimSpace(lines[i+1])
		if !strings.HasPrefix(lines[i+1], "\t") {
			continue
		}
		i++
		if strings.HasPrefix(fn, "runtime.") || strings.HasPrefix(fn, "runtime/") ||
			strings.HasPrefix(fn, "panic(") || strings.HasPrefix(fn, "github.com/yarlson/arc.") {
			continue
		}
		if offset := strings.Index(loc, " +0x"); offset >= 0 {
			loc = loc[:offset]
		}
		return loc
	}
	return ""
}

func describeFailure(err error) failure {
	f := failure{Message: err.Error()}
	var le *loaderError
	if errors.As(err, &le) {
		f.Route = le.route.ID
		f.Source = le.route.source
		f.Message = le.err.Error()
	}
	var pe *panicError
	if errors.As(err, &pe) {
		f.Stack = string(pe.stack)
		f.Location = panicSite(pe.stack)
	}
	return f
}

func (a *App) logFailureDetails(msg string, r *http.Request, f failure) {
	// Log the path without the query string: queries can carry tokens.
	attrs := []any{"method", r.Method, "path", r.URL.Path, "error", f.Message}
	if f.Route != "" {
		attrs = append(attrs, "route", f.Route)
	}
	if f.Action != "" {
		attrs = append(attrs, "action", f.Action)
	}
	if f.Query != "" {
		attrs = append(attrs, "query", f.Query)
	}
	if f.Source != "" {
		attrs = append(attrs, "source", f.Source)
	}
	if f.Location != "" {
		attrs = append(attrs, "location", f.Location)
	}
	if f.Stack != "" {
		attrs = append(attrs, "stack", f.Stack)
	}
	a.logger.ErrorContext(r.Context(), msg, attrs...)
}

func (a *App) logFailure(msg string, r *http.Request, err error) failure {
	f := describeFailure(err)
	a.logFailureDetails(msg, r, f)
	return f
}

func (a *App) statusErrorPayload(err error, se *StatusError) map[string]any {
	payload := map[string]any{
		"status":  se.Status,
		"message": se.Message,
	}
	var le *loaderError
	if errors.As(err, &le) && le.route != nil {
		payload["route"] = le.route.ID
		if a.devMode() && le.route.source != "" {
			payload["source"] = le.route.source
		}
	}
	return payload
}

func (a *App) writeLoaderError(w http.ResponseWriter, r *http.Request, isNDJSON bool, stream *deferStream, res chainResult, err error) {
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		stream.closeWhenDone()
		res.response.apply(w.Header())
		errPayload := a.statusErrorPayload(err, statusErr)
		if isNDJSON {
			rc := http.NewResponseController(w)
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.WriteHeader(statusErr.Status)
			enc := json.NewEncoder(w)
			if encErr := enc.Encode(a.errorFramePayload(r, res, statusErr.Status, errPayload)); encErr != nil {
				return
			}
			_ = rc.Flush()
			streamNDJSONDefers(r.Context(), w, rc, enc, stream)
			return
		}
		a.writeHTMLRoute(w, r, stream, res, statusErr.Status, errPayload)
		return
	}

	f := a.logFailure("arc: loader failed", r, err)
	if !a.devMode() {
		errPayload := map[string]any{
			"status":  http.StatusInternalServerError,
			"message": "loader error",
			"route":   f.Route,
		}
		if isNDJSON {
			stream.closeWhenDone()
			rc := http.NewResponseController(w)
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			enc := json.NewEncoder(w)
			if encErr := enc.Encode(a.errorFramePayload(r, res, http.StatusInternalServerError, errPayload)); encErr != nil {
				return
			}
			_ = rc.Flush()
			streamNDJSONDefers(r.Context(), w, rc, enc, stream)
			return
		}
		if a.assetsConfigured {
			stream.closeWhenDone()
			a.writeHTMLRoute(w, r, stream, res, http.StatusInternalServerError, errPayload)
			return
		}
		stream.abort()
		http.Error(w, "loader error", http.StatusInternalServerError)
		return
	}
	stream.abort()
	f = withSnippet(f)
	if isNDJSON {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(a.errorFramePayload(r, res, http.StatusInternalServerError, f))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	_ = devErrorTmpl.Execute(w, struct {
		failure
		Generation string
		Nonce      string
	}{f, a.devGeneration, a.requestNonce(r)})
}

// devErrorTmpl renders a loader failure on a full page load in dev mode. The
// React app is not mounted on this page, so it reloads itself when `arc dev`
// reports a rebuilt server, or a build newer than the one that served it.
var devErrorTmpl = template.Must(template.New("arc-dev-error").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>arc: loader failed</title>
  <style{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}}>body{margin:0;padding:2rem;background:#18181b;color:#f4f4f5;font:14px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace}h1{margin:0 0 1rem;color:#f87171;font-size:16px}pre{white-space:pre-wrap;padding:1rem;background:#09090b;border-radius:6px;overflow:auto}</style>
</head>
<body>
  <h1>{{.Message}}</h1>
  {{- if .Route}}
  <p>Route <b>{{.Route}}</b> registered at {{.Source}}</p>
  {{- end}}
  {{- if .Stack}}
  <pre>{{.Stack}}</pre>
  {{- end}}
  <script{{- if .Nonce}} nonce="{{.Nonce}}"{{- end}}>var g={{.Generation}};new EventSource("/_arc/dev/events").onmessage=function(e){var m=JSON.parse(e.data);if(m.type==="reload"||(m.type==="hello"&&g&&m.generation!==g))location.reload()};</script>
</body>
</html>
`))

type devManifestRoute struct {
	ID      string `json:"id"`
	Pattern string `json:"pattern"`
	Layout  bool   `json:"layout"`
	Parent  string `json:"parent,omitempty"`
	GoType  string `json:"goType"`
	Source  string `json:"source,omitempty"`
}

type devManifestAction struct {
	Name   string `json:"name"`
	Input  string `json:"input"`
	Output string `json:"output"`
	Source string `json:"source,omitempty"`
	// InputExample is the JSON encoding of the input type's zero value.
	InputExample json.RawMessage `json:"inputExample,omitempty"`
}

func (a *App) handleDevManifest(w http.ResponseWriter, r *http.Request) {
	routes := make([]devManifestRoute, len(a.routes))
	for i, rt := range a.routes {
		routes[i] = devManifestRoute{
			ID:      rt.ID,
			Pattern: rt.Pattern,
			Layout:  rt.IsLayout,
			GoType:  rt.dataType.String(),
			Source:  rt.source,
		}
		if rt.parent != nil {
			routes[i].Parent = rt.parent.ID
		}
	}
	actions := make([]devManifestAction, len(a.actions))
	for i, act := range a.actions {
		actions[i] = devManifestAction{
			Name:   act.name,
			Input:  act.inType.String(),
			Output: act.outType.String(),
			Source: act.source,
		}
		if example, err := json.Marshal(reflect.New(act.inType).Elem().Interface()); err == nil {
			actions[i].InputExample = example
		}
	}
	queries := make([]devManifestAction, len(a.queries))
	for i, q := range a.queries {
		queries[i] = devManifestAction{
			Name:   q.name,
			Input:  q.inType.String(),
			Output: q.outType.String(),
			Source: q.source,
		}
		if example, err := json.Marshal(reflect.New(q.inType).Elem().Interface()); err == nil {
			queries[i].InputExample = example
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"routes": routes, "actions": actions, "queries": queries})
}
