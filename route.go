package arc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
)

// HeadTag represents a custom <meta> element rendered in <head>.
// Set Name (for example "theme-color") or Property (for example "article:author")
// alongside Content.
type HeadTag struct {
	Name     string `json:"name,omitempty"`
	Property string `json:"property,omitempty"`
	Content  string `json:"content,omitempty"`
}

// HeadLink represents a custom <link> element rendered in <head>.
type HeadLink struct {
	Rel         string `json:"rel,omitempty"`
	Href        string `json:"href,omitempty"`
	Type        string `json:"type,omitempty"`
	Sizes       string `json:"sizes,omitempty"`
	Media       string `json:"media,omitempty"`
	As          string `json:"as,omitempty"`
	CrossOrigin string `json:"crossOrigin,omitempty"`
}

// Head defines dynamic document metadata rendered into <head> on initial GET
// and synchronized on client-side soft navigation.
type Head struct {
	Title         string
	Description   string
	Canonical     string
	OGTitle       string
	OGImage       string
	TitleTemplate string     `json:",omitempty"`
	Robots        string     `json:",omitempty"`
	OGDescription string     `json:",omitempty"`
	OGType        string     `json:",omitempty"`
	OGURL         string     `json:",omitempty"`
	TwitterCard   string     `json:",omitempty"`
	Lang          string     `json:",omitempty"`
	Dir           string     `json:",omitempty"`
	HTMLClass     string     `json:",omitempty"`
	Meta          []HeadTag  `json:",omitempty"`
	Links         []HeadLink `json:",omitempty"`
	JSONLD        any        `json:",omitempty"`
}

// RedirectError signals that a loader or action wants to redirect the client.
type RedirectError struct {
	URL  string
	Code int
}

func (e *RedirectError) Error() string {
	return fmt.Sprintf("redirect %d to %s", e.Code, e.URL)
}

// Redirect returns an error that redirects the client to a relative or allowed path.
func Redirect(target string, code int) error {
	if code == 0 {
		code = http.StatusSeeOther
	}
	return &RedirectError{URL: target, Code: code}
}

// Route represents a registered layout or page segment in the route tree.
type Route struct {
	ID         string
	Pattern    string
	IsLayout   bool
	parent     *Route
	loader     func(ctx context.Context, w *Responder, r *http.Request) (any, error)
	meta       func(data any) Head
	middleware []func(http.Handler) http.Handler
	cache      *CacheControl
	dataType   reflect.Type
	source     string
}

func (r *Route) chain() []*Route {
	var out []*Route
	for cur := r; cur != nil; cur = cur.parent {
		out = append(out, cur)
	}
	slices.Reverse(out)
	return out
}

func (r *Route) chainMiddleware() []func(http.Handler) http.Handler {
	var out []func(http.Handler) http.Handler
	for _, node := range r.chain() {
		out = append(out, node.middleware...)
	}
	return out
}

func wrapMiddleware(h http.Handler, mw []func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}

// RouteOption configures a Layout or Page registration.
type RouteOption func(*routeConfig)

type routeConfig struct {
	parent     *Route
	meta       func(data any) Head
	middleware []func(http.Handler) http.Handler
	cache      *CacheControl
}

// Parent attaches a route beneath a parent layout route.
func Parent(parent *Route) RouteOption {
	return func(c *routeConfig) {
		c.parent = parent
	}
}

// Use attaches standard net/http middleware to a Layout or Page.
// Middleware on a Layout runs sequentially from root to leaf before any
// loaders in the route chain start.
func Use(mw ...func(http.Handler) http.Handler) RouteOption {
	return func(c *routeConfig) {
		for _, fn := range mw {
			if fn != nil {
				c.middleware = append(c.middleware, fn)
			}
		}
	}
}

// Meta computes dynamic <head> metadata from a route's typed loader data.
func Meta[T any](fn func(T) Head) RouteOption {
	return func(c *routeConfig) {
		c.meta = func(data any) Head {
			typed, ok := data.(T)
			if !ok {
				return Head{}
			}
			return fn(typed)
		}
	}
}

// Layout registers a non-leaf layout segment that wraps child routes.
func Layout[T any](app *App, pattern, id string, loader func(context.Context, *Responder, *http.Request) (T, error), opts ...RouteOption) *Route {
	return registerRoute(app, pattern, id, true, loader, opts...)
}

// Page registers a leaf page route on the application's ServeMux.
func Page[T any](app *App, pattern, id string, loader func(context.Context, *Responder, *http.Request) (T, error), opts ...RouteOption) *Route {
	rt := registerRoute(app, pattern, id, false, loader, opts...)
	app.mux.Handle("GET "+pattern, app.pageHandler(rt, http.StatusOK))
	app.pageMux.Handle("GET "+pattern, app.revalHandler(rt))
	return rt
}

// NotFoundPage registers a fallback page rendered with HTTP 404 when no
// registered route matches a GET or HEAD request. Register the home page with
// "/{$}" so unmatched paths reach the not-found page.
func NotFoundPage[T any](app *App, id string, loader func(context.Context, *Responder, *http.Request) (T, error), opts ...RouteOption) *Route {
	if app.notFoundRoute != nil {
		panic("arc: duplicate not found page")
	}
	rt := registerRoute(app, "", id, false, loader, opts...)
	app.notFoundRoute = rt
	return rt
}

func registerRoute[T any](app *App, pattern, id string, isLayout bool, loader func(context.Context, *Responder, *http.Request) (T, error), opts ...RouteOption) *Route {
	if id == "" {
		panic("arc: route id must not be empty")
	}
	if _, exists := app.routesByID[id]; exists {
		panic("arc: duplicate route id: " + id)
	}
	var cfg routeConfig
	for _, opt := range opts {
		opt(&cfg)
	}

	wrappedLoader := func(ctx context.Context, w *Responder, r *http.Request) (any, error) {
		if loader == nil {
			var zero T
			return zero, nil
		}
		return loader(ctx, w, r)
	}

	rt := &Route{
		ID:         id,
		Pattern:    pattern,
		IsLayout:   isLayout,
		parent:     cfg.parent,
		loader:     wrappedLoader,
		meta:       cfg.meta,
		middleware: cfg.middleware,
		cache:      cfg.cache,
		dataType:   reflect.TypeFor[T](),
		source:     callerSource(3),
	}
	app.routes = append(app.routes, rt)
	app.routesByID[id] = rt
	return rt
}

type matchPayload struct {
	ID   string `json:"id"`
	Data any    `json:"data"`
}

type chainResult struct {
	matches    []matchPayload
	chainIDs   []string
	layoutKeys map[string]string
	head       Head
	params     map[string]string
	timingMS   map[string]float64
	// heads holds the metadata of each executed route that has arc.Meta.
	heads    map[string]Head
	response *Responder
}

type loadedEntry struct {
	hasKey bool
	key    string
}

// layoutInstanceKey builds a deterministic parameter key for chain[idx] from
// all wildcards declared in chain[0..idx]. Parameterless layouts have key "".
func layoutInstanceKey(r *http.Request, chain []*Route, idx int) string {
	var seen map[string]bool
	var parts []string
	for i := 0; i <= idx; i++ {
		for segment := range strings.SplitSeq(chain[i].Pattern, "/") {
			name, ok := pathWildcard(segment)
			if !ok {
				continue
			}
			if seen == nil {
				seen = make(map[string]bool)
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			parts = append(parts, url.QueryEscape(name)+"="+url.QueryEscape(r.PathValue(name)))
		}
	}
	return strings.Join(parts, "&")
}

func shouldSkipLayout(node *Route, key string, loaded map[string]loadedEntry) bool {
	if !node.IsLayout || len(loaded) == 0 {
		return false
	}
	entry, ok := loaded[node.ID]
	if !ok {
		return false
	}
	if !entry.hasKey {
		return true
	}
	return entry.key == key
}

// loaderError names the route whose loader failed, for logs and dev diagnostics.
type loaderError struct {
	route *Route
	err   error
}

func (e *loaderError) Error() string { return fmt.Sprintf("loader %s: %v", e.route.ID, e.err) }
func (e *loaderError) Unwrap() error { return e.err }

type panicError struct {
	value any
	stack []byte
}

func (e *panicError) Error() string { return fmt.Sprintf("panic: %v", e.value) }

func (a *App) runChain(ctx context.Context, r *http.Request, leaf *Route, loaded map[string]loadedEntry, only map[string]bool, stream *deferStream) (chainResult, error) {
	chain := leaf.chain()
	results := make([]matchPayload, len(chain))
	errs := make([]error, len(chain))
	durations := make([]time.Duration, len(chain))
	responders := make([]*Responder, len(chain))
	routeCtxs := make([]context.Context, len(chain))
	routeCancels := make([]context.CancelFunc, len(chain))
	chainIDs := make([]string, len(chain))
	layoutKeys := make(map[string]string)
	skipped := make([]bool, len(chain))
	isNDJSON := wantsNDJSON(r)
	for i, node := range chain {
		chainIDs[i] = node.ID
		if node.IsLayout {
			key := layoutInstanceKey(r, chain, i)
			layoutKeys[node.ID] = key
		}
		if len(only) > 0 {
			skipped[i] = !only[node.ID]
		} else if node.IsLayout {
			skipped[i] = shouldSkipLayout(node, layoutKeys[node.ID], loaded)
		}
		if skipped[i] {
			if node.cache != nil {
				copied := *node.cache
				responders[i] = &Responder{cache: &copied}
			}
			continue
		}
		resp := newResponder()
		if node.cache != nil {
			copied := *node.cache
			resp.cache = &copied
		}
		responders[i] = resp
		routeCtxs[i], routeCancels[i] = context.WithCancel(ctx)
	}

	cancelFrom := func(start int) {
		if stream != nil {
			stream.setMaxRouteIdx(start - 1)
		}
		if q, ok := r.Context().Value(afterQueueKey{}).(*afterQueue); ok && q != nil {
			q.setMaxRouteIdx(start - 1)
		}
		for j := start; j < len(routeCancels); j++ {
			if routeCancels[j] != nil {
				routeCancels[j]()
			}
		}
	}

	var wg sync.WaitGroup
	for i, node := range chain {
		if skipped[i] {
			continue
		}
		wg.Add(1)
		go func(idx int, nd *Route, w *Responder, rctx context.Context) {
			defer wg.Done()
			start := time.Now()
			nodeCtx := context.WithValue(rctx, routeKey{}, nd.ID)
			nodeCtx = context.WithValue(nodeCtx, routeIdxKey{}, idx)
			nodeCtx = context.WithValue(nodeCtx, routeCancelCtxKey{}, rctx)
			var finish func(error)
			if a.hooks.OnLoader != nil {
				var nextCtx context.Context
				nextCtx, finish = a.hooks.OnLoader(nodeCtx, LoaderEvent{
					RouteID: nd.ID,
					Pattern: nd.Pattern,
					Path:    r.URL.Path,
					NDJSON:  isNDJSON,
				})
				if nextCtx != nil {
					nodeCtx = nextCtx
				}
			}
			var hookErr error
			defer func() {
				durations[idx] = time.Since(start)
				if rec := recover(); rec != nil {
					pe := &panicError{value: rec, stack: debug.Stack()}
					errs[idx] = &loaderError{route: nd, err: pe}
					hookErr = pe
				}
				if errs[idx] != nil {
					cancelFrom(idx)
				}
				if finish != nil {
					finish(hookErr)
				}
			}()
			data, err := nd.loader(nodeCtx, w, r)
			if err != nil {
				errs[idx] = err
				hookErr = err
				return
			}
			results[idx] = matchPayload{ID: nd.ID, Data: data}
		}(i, node, responders[i], routeCtxs[i])
	}
	wg.Wait()

	buildPartial := func(limit int, includeLimitResponder bool) chainResult {
		partialKeys := make(map[string]string)
		for i := 0; i < limit; i++ {
			if chain[i].IsLayout {
				partialKeys[chain[i].ID] = layoutKeys[chain[i].ID]
			}
		}
		res := chainResult{
			matches:    make([]matchPayload, 0, limit),
			chainIDs:   chainIDs,
			layoutKeys: partialKeys,
			params:     pathParams(r, leaf.Pattern),
			timingMS:   make(map[string]float64, limit),
			heads:      make(map[string]Head),
		}
		respLimit := limit
		if includeLimitResponder && limit < len(responders) {
			respLimit = limit + 1
		}
		res.response = mergeResponders(responders[:respLimit])
		var headsInOrder []Head
		for i := 0; i < limit; i++ {
			if skipped[i] {
				continue
			}
			node := chain[i]
			res.matches = append(res.matches, results[i])
			res.timingMS[node.ID] = float64(durations[i].Microseconds()) / 1000
			if node.meta != nil {
				h := node.meta(results[i].Data)
				res.heads[node.ID] = h
				headsInOrder = append(headsInOrder, h)
			}
		}
		res.head = resolveHead(headsInOrder)
		return res
	}

	for i, err := range errs {
		if err == nil {
			continue
		}
		var redir *RedirectError
		if errors.As(err, &redir) {
			return chainResult{response: mergeResponders(responders[:i+1])}, redir
		}
		var statusErr *StatusError
		isStatusErr := errors.As(err, &statusErr)
		partial := buildPartial(i, isStatusErr)
		if !isStatusErr {
			partial.response = nil
		}
		var le *loaderError
		if !errors.As(err, &le) {
			err = &loaderError{route: chain[i], err: err}
		}
		return partial, err
	}

	return buildPartial(len(chain), false), nil
}

// pathWildcard returns the name of a ServeMux wildcard segment such as
// "{id}" or "{path...}". It reports false for literals and "{$}".
func pathWildcard(segment string) (string, bool) {
	if len(segment) < 3 || segment[0] != '{' || segment[len(segment)-1] != '}' {
		return "", false
	}
	name := strings.TrimSuffix(segment[1:len(segment)-1], "...")
	if name == "" || name == "$" {
		return "", false
	}
	return name, true
}

func pathParams(r *http.Request, pattern string) map[string]string {
	params := make(map[string]string)
	for segment := range strings.SplitSeq(pattern, "/") {
		if name, ok := pathWildcard(segment); ok {
			params[name] = r.PathValue(name)
		}
	}
	return params
}

// callerSource returns "file:line" of a caller on the stack: skip 1 is the
// function that calls callerSource.
func callerSource(skip int) string {
	_, file, line, ok := runtime.Caller(skip)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s:%d", file, line)
}

func resolveHead(heads []Head) Head {
	var base Head
	var activeTemplate string
	var metaList []HeadTag
	metaIndex := make(map[string]int)
	var linksList []HeadLink

	for _, next := range heads {
		if next.Title != "" {
			if activeTemplate != "" {
				base.Title = strings.Replace(activeTemplate, "%s", next.Title, 1)
			} else {
				base.Title = next.Title
			}
		}
		if next.TitleTemplate != "" {
			activeTemplate = next.TitleTemplate
			base.TitleTemplate = next.TitleTemplate
		}
		if next.Description != "" {
			base.Description = next.Description
		}
		if next.Canonical != "" {
			base.Canonical = next.Canonical
		}
		if next.Robots != "" {
			base.Robots = next.Robots
		}
		if next.OGTitle != "" {
			base.OGTitle = next.OGTitle
		}
		if next.OGDescription != "" {
			base.OGDescription = next.OGDescription
		}
		if next.OGType != "" {
			base.OGType = next.OGType
		}
		if next.OGURL != "" {
			base.OGURL = next.OGURL
		}
		if next.OGImage != "" {
			base.OGImage = next.OGImage
		}
		if next.TwitterCard != "" {
			base.TwitterCard = next.TwitterCard
		}
		if next.Lang != "" {
			base.Lang = next.Lang
		}
		if next.Dir != "" {
			base.Dir = next.Dir
		}
		if next.HTMLClass != "" {
			base.HTMLClass = next.HTMLClass
		}
		for _, tag := range next.Meta {
			if tag.Name == "" && tag.Property == "" {
				continue
			}
			var key string
			if tag.Name != "" {
				key = "name:" + tag.Name
			} else {
				key = "property:" + tag.Property
			}
			if idx, ok := metaIndex[key]; ok {
				metaList[idx] = tag
			} else {
				metaIndex[key] = len(metaList)
				metaList = append(metaList, tag)
			}
		}
		for _, link := range next.Links {
			if link.Rel == "" || link.Href == "" {
				continue
			}
			linksList = append(linksList, link)
		}
		if hasJSONLD(next.JSONLD) {
			base.JSONLD = next.JSONLD
		}
	}
	if len(metaList) > 0 {
		base.Meta = metaList
	}
	if len(linksList) > 0 {
		base.Links = linksList
	}
	return base
}

func hasJSONLD(v any) bool {
	if v == nil {
		return false
	}
	if raw, ok := v.(json.RawMessage); ok {
		trimmed := bytes.TrimSpace(raw)
		return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return !rv.IsNil()
	}
	return true
}
