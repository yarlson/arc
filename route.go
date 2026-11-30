package arc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sync"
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
	}
	app.routes = append(app.routes, rt)
	app.routesByID[id] = rt
	return rt
}

type matchPayload struct {
	ID   string `json:"id"`
	Data any    `json:"data"`
}

func runChain(ctx context.Context, r *http.Request, leaf *Route, skipIDs map[string]bool) ([]matchPayload, []string, Head, error) {
	chain := leaf.chain()
	results := make([]matchPayload, len(chain))
	errs := make([]error, len(chain))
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
			defer func() {
				if rec := recover(); rec != nil {
					errs[idx] = fmt.Errorf("panic in loader %s: %v", nd.ID, rec)
				}
			}()
			data, err := nd.loader(ctx, r)
			if err != nil {
				errs[idx] = err
				return
			}
			results[idx] = matchPayload{ID: nd.ID, Data: data}
		}(i, node)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			var redir *RedirectError
			if errors.As(err, &redir) {
				return nil, nil, Head{}, redir
			}
			return nil, nil, Head{}, err
		}
	}

	var head Head
	active := make([]matchPayload, 0, len(chain))
	for i, node := range chain {
		if node.IsLayout && skipIDs[node.ID] {
			continue
		}
		active = append(active, results[i])
		if node.meta != nil {
			head = mergeHead(head, node.meta(results[i].Data))
		}
	}
	return active, chainIDs, head, nil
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
