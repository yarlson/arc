package arc

import "context"

// LoaderEvent describes a route loader invocation passed to Hooks.OnLoader.
type LoaderEvent struct {
	RouteID string
	Pattern string
	Path    string
	NDJSON  bool
}

// ActionEvent describes an action invocation passed to Hooks.OnAction.
type ActionEvent struct {
	Name   string
	Path   string
	NDJSON bool
}

// QueryEvent describes a query invocation passed to Hooks.OnQuery.
type QueryEvent struct {
	Name string
	Path string
}

// DeferEvent describes an arc.Async goroutine execution passed to Hooks.OnDefer.
type DeferEvent struct {
	RouteID string
	ID      int64
	Path    string
}

// Hooks provides zero-dependency lifecycle callbacks for tracing, metrics, and
// error reporting. Each hook may return a derived context and an optional finish
// callback invoked with the operation's error (nil on success).
type Hooks struct {
	OnLoader func(ctx context.Context, e LoaderEvent) (context.Context, func(err error))
	OnAction func(ctx context.Context, e ActionEvent) (context.Context, func(err error))
	OnQuery  func(ctx context.Context, e QueryEvent) (context.Context, func(err error))
	OnDefer  func(ctx context.Context, e DeferEvent) (context.Context, func(err error))
}

// WithHooks configures lifecycle hooks for loaders, actions, and deferred values.
func WithHooks(h Hooks) Option {
	return func(a *App) {
		a.hooks = h
	}
}
