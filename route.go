package arc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
)

// Head defines dynamic document metadata rendered into <head> on initial GET.
type Head struct {
	Title       string
	Description string
	Canonical   string
	OGTitle     string
	OGImage     string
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
	ID       string
	Pattern  string
	IsLayout bool
	parent   *Route
	loader   func(ctx context.Context, r *http.Request) (any, error)
	meta     func(data any) Head
	dataType reflect.Type
	source   string
}

func (r *Route) chain() []*Route {
	var out []*Route
	for cur := r; cur != nil; cur = cur.parent {
		out = append(out, cur)
	}
	slices.Reverse(out)
	return out
}

// RouteOption configures a Layout or Page registration.
type RouteOption func(*routeConfig)

type routeConfig struct {
	parent *Route
	meta   func(data any) Head
}

// Parent attaches a route beneath a parent layout route.
func Parent(parent *Route) RouteOption {
	return func(c *routeConfig) {
		c.parent = parent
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
func Layout[T any](app *App, pattern, id string, loader func(context.Context, *http.Request) (T, error), opts ...RouteOption) *Route {
	return registerRoute(app, pattern, id, true, loader, opts...)
}

// Page registers a leaf page route on the application's ServeMux.
func Page[T any](app *App, pattern, id string, loader func(context.Context, *http.Request) (T, error), opts ...RouteOption) *Route {
	rt := registerRoute(app, pattern, id, false, loader, opts...)
	app.mux.HandleFunc("GET "+pattern, func(w http.ResponseWriter, r *http.Request) {
		app.servePage(w, r, rt)
	})
	app.pageMux.HandleFunc("GET "+pattern, func(w http.ResponseWriter, r *http.Request) {
		// Used internally by action revalidation to match X-Arc-Route with PathValue extraction.
		app.serveRevalidatedPage(w, r, rt)
	})
	return rt
}

func registerRoute[T any](app *App, pattern, id string, isLayout bool, loader func(context.Context, *http.Request) (T, error), opts ...RouteOption) *Route {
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

	wrappedLoader := func(ctx context.Context, r *http.Request) (any, error) {
		if loader == nil {
			var zero T
			return zero, nil
		}
		return loader(ctx, r)
	}

	rt := &Route{
		ID:       id,
		Pattern:  pattern,
		IsLayout: isLayout,
		parent:   cfg.parent,
		loader:   wrappedLoader,
		meta:     cfg.meta,
		dataType: reflect.TypeFor[T](),
		source:   callerSource(3),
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
	matches  []matchPayload
	chainIDs []string
	head     Head
	params   map[string]string
	timingMS map[string]float64
	// heads holds the metadata of each executed route that has arc.Meta.
	heads map[string]Head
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

func runChain(ctx context.Context, r *http.Request, leaf *Route, skipIDs map[string]bool) (chainResult, error) {
	chain := leaf.chain()
	results := make([]matchPayload, len(chain))
	errs := make([]error, len(chain))
	durations := make([]time.Duration, len(chain))
	chainIDs := make([]string, len(chain))
	for i, node := range chain {
		chainIDs[i] = node.ID
	}

	var wg sync.WaitGroup
	for i, node := range chain {
		if node.IsLayout && skipIDs[node.ID] {
			continue
		}
		wg.Add(1)
		go func(idx int, nd *Route) {
			defer wg.Done()
			start := time.Now()
			defer func() {
				durations[idx] = time.Since(start)
				if rec := recover(); rec != nil {
					errs[idx] = &loaderError{route: nd, err: &panicError{value: rec, stack: debug.Stack()}}
				}
			}()
			data, err := nd.loader(context.WithValue(ctx, routeKey{}, nd.ID), r)
			if err != nil {
				errs[idx] = err
				return
			}
			results[idx] = matchPayload{ID: nd.ID, Data: data}
		}(i, node)
	}
	wg.Wait()

	for i, err := range errs {
		if err == nil {
			continue
		}
		var redir *RedirectError
		if errors.As(err, &redir) {
			return chainResult{}, redir
		}
		var le *loaderError
		if !errors.As(err, &le) {
			err = &loaderError{route: chain[i], err: err}
		}
		return chainResult{}, err
	}

	res := chainResult{
		matches:  make([]matchPayload, 0, len(chain)),
		chainIDs: chainIDs,
		params:   pathParams(r, leaf.Pattern),
		timingMS: make(map[string]float64, len(chain)),
		heads:    make(map[string]Head),
	}
	for i, node := range chain {
		if node.IsLayout && skipIDs[node.ID] {
			continue
		}
		res.matches = append(res.matches, results[i])
		res.timingMS[node.ID] = float64(durations[i].Microseconds()) / 1000
		if node.meta != nil {
			h := node.meta(results[i].Data)
			res.heads[node.ID] = h
			res.head = mergeHead(res.head, h)
		}
	}
	return res, nil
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

func mergeHead(base, next Head) Head {
	if next.Title != "" {
		base.Title = next.Title
	}
	if next.Description != "" {
		base.Description = next.Description
	}
	if next.Canonical != "" {
		base.Canonical = next.Canonical
	}
	if next.OGTitle != "" {
		base.OGTitle = next.OGTitle
	}
	if next.OGImage != "" {
		base.OGImage = next.OGImage
	}
	return base
}
