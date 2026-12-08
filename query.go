package arc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"runtime/debug"
)

// QueryOption configures a Query registration.
type QueryOption func(*queryConfig)

type queryConfig struct {
	middleware []func(http.Handler) http.Handler
	cache      *CacheControl
}

// QueryUse attaches standard net/http middleware to an individual query.
func QueryUse(mw ...func(http.Handler) http.Handler) QueryOption {
	return func(c *queryConfig) {
		for _, fn := range mw {
			if fn != nil {
				c.middleware = append(c.middleware, fn)
			}
		}
	}
}

// QueryCache sets a static Cache-Control policy for a Query endpoint.
// The query handler can override it per request via w.SetCacheControl(...).
func QueryCache(cc CacheControl) QueryOption {
	return func(c *queryConfig) {
		copied := cc
		c.cache = &copied
	}
}

// WithQueryMiddleware attaches standard net/http middleware that runs before
// every registered query handler (and before any per-query QueryUse middleware).
func WithQueryMiddleware(mw ...func(http.Handler) http.Handler) Option {
	return func(a *App) {
		for _, fn := range mw {
			if fn != nil {
				a.queryMiddleware = append(a.queryMiddleware, fn)
			}
		}
	}
}

type registeredQuery struct {
	name       string
	inType     reflect.Type
	outType    reflect.Type
	invoke     func(ctx context.Context, w *Responder, r *http.Request) (any, error)
	middleware []func(http.Handler) http.Handler
	cache      *CacheControl
	source     string
}

// Query registers a named, typed read-only server query exposed at
// GET /_arc/query/{name}. Query inputs are decoded from URL query parameters.
func Query[In, Out any](app *App, name string, fn func(context.Context, *Responder, *http.Request, In) (Out, error), opts ...QueryOption) {
	if name == "" {
		panic("arc: query name must not be empty")
	}
	if _, exists := app.queriesByName[name]; exists {
		panic("arc: duplicate query name: " + name)
	}
	var cfg queryConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	reg := registeredQuery{
		name:    name,
		inType:  reflect.TypeFor[In](),
		outType: reflect.TypeFor[Out](),
		invoke: func(ctx context.Context, w *Responder, r *http.Request) (any, error) {
			var in In
			if err := decodeQueryInput(r, &in); err != nil {
				return nil, err
			}
			return fn(ctx, w, r, in)
		},
		middleware: cfg.middleware,
		cache:      cfg.cache,
		source:     callerSource(2),
	}
	app.queries = append(app.queries, reg)
	app.queriesByName[name] = reg
}

func decodeQueryInput[In any](r *http.Request, dst *In) error {
	vals, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return badInputError{err: err}
	}
	return decodeValues(vals, dst, false)
}

func (a *App) handleQuery(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	q, ok := a.queriesByName[name]
	if !ok {
		http.NotFound(w, r)
		return
	}

	resp := newResponder()
	if q.cache != nil {
		copied := *q.cache
		resp.cache = &copied
	}

	run := func(w http.ResponseWriter, r *http.Request) {
		a.executeQuery(w, r, q, resp)
	}

	totalMW := len(a.queryMiddleware) + len(q.middleware)
	if totalMW == 0 {
		run(w, r)
		return
	}
	mw := make([]func(http.Handler) http.Handler, 0, totalMW)
	mw = append(mw, a.queryMiddleware...)
	mw = append(mw, q.middleware...)
	wrapMiddleware(http.HandlerFunc(run), mw).ServeHTTP(w, r)
}

func (a *App) executeQuery(w http.ResponseWriter, r *http.Request, q registeredQuery, resp *Responder) {
	var finish func(error)
	if a.hooks.OnQuery != nil {
		var nextCtx context.Context
		nextCtx, finish = a.hooks.OnQuery(r.Context(), QueryEvent{
			Name: q.name,
			Path: r.URL.Path,
		})
		if nextCtx != nil {
			r = r.WithContext(nextCtx)
		}
	}

	out, err := invokeQuery(q, resp, r)
	if finish != nil {
		finish(err)
	}
	if err != nil {
		var badIn badInputError
		if errors.As(err, &badIn) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "invalid query input",
			})
			return
		}
		var statusErr *StatusError
		if errors.As(err, &statusErr) {
			resp.apply(w.Header())
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(statusErr.Status)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     false,
				"status": statusErr.Status,
				"error":  statusErr.Message,
			})
			return
		}
		var userErr *UserError
		if errors.As(err, &userErr) {
			resp.apply(w.Header())
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnprocessableEntity)
			payload := map[string]any{
				"ok":    false,
				"error": userErr.Message,
			}
			if len(userErr.Fields) > 0 {
				payload["fields"] = userErr.Fields
			}
			_ = json.NewEncoder(w).Encode(payload)
			return
		}
		a.writeQueryInternalError(w, r, q, err)
		return
	}

	body, err := json.Marshal(map[string]any{
		"ok":   true,
		"data": out,
	})
	if err != nil {
		a.writeQueryInternalError(w, r, q, err)
		return
	}

	resp.applyQuery(w.Header())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (a *App) writeQueryInternalError(w http.ResponseWriter, r *http.Request, q registeredQuery, err error) {
	f := describeFailure(err)
	f.Query = q.name
	f.Source = q.source
	a.logFailureDetails("arc: query failed", r, f)
	payload := map[string]any{
		"ok":    false,
		"error": "query failed",
	}
	if a.devMode() {
		payload["error"] = f.Message
		payload["dev"] = withSnippet(f)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(payload)
}

func invokeQuery(q registeredQuery, resp *Responder, r *http.Request) (out any, err error) {
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		if rec == http.ErrAbortHandler {
			panic(rec)
		}
		err = &panicError{value: rec, stack: debug.Stack()}
	}()
	return q.invoke(r.Context(), resp, r)
}
