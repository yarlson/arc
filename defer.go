package arc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

type deferMarker interface {
	deferValueType() reflect.Type
}

// Defer represents an asynchronous value resolved in a goroutine and streamed
// to the client as a Promise<T>.
type Defer[T any] struct {
	id int64
}

func (Defer[T]) deferValueType() reflect.Type {
	return reflect.TypeFor[T]()
}

// MarshalJSON encodes the deferred reference placeholder consumed by the client runtime.
func (d Defer[T]) MarshalJSON() ([]byte, error) {
	return fmt.Appendf(nil, `{"$defer":%d}`, d.id), nil
}

type deferFrame struct {
	Kind     string   `json:"kind"`
	ID       int64    `json:"id"`
	OK       bool     `json:"ok"`
	Value    any      `json:"value,omitempty"`
	Error    string   `json:"error,omitempty"`
	Dev      *failure `json:"dev,omitempty"`
	routeIdx int      `json:"-"`
}

type streamKey struct{}

// routeIdxKey and routeCancelCtxKey associate a loader's Async calls with its
// position in the route chain so failed/descendant routes can be canceled and
// filtered out without tying Async cancellation to per-loader hook timeouts.
type routeIdxKey struct{}
type routeCancelCtxKey struct{}

// valueOnlyContext pairs the lifetime/cancellation of cancelParent with the
// context values of values (e.g., trace spans attached by Hooks.OnLoader).
type valueOnlyContext struct {
	cancelParent context.Context
	values       context.Context
}

func (c valueOnlyContext) Deadline() (time.Time, bool) { return c.cancelParent.Deadline() }
func (c valueOnlyContext) Done() <-chan struct{}       { return c.cancelParent.Done() }
func (c valueOnlyContext) Err() error                  { return c.cancelParent.Err() }
func (c valueOnlyContext) Value(key any) any           { return c.values.Value(key) }

type deferStream struct {
	ctx         context.Context
	cancel      context.CancelFunc
	nextID      atomic.Int64
	maxRouteIdx atomic.Int32
	frames      chan deferFrame
	wg          sync.WaitGroup
	app         *App
	path        string // request path without the query string, for logs
}

// routeKey holds the ID of the route whose loader received the context.
type routeKey struct{}

func (a *App) newDeferStream(r *http.Request) (*deferStream, context.Context) {
	cctx, cancel := context.WithCancel(r.Context())
	s := &deferStream{
		cancel: cancel,
		frames: make(chan deferFrame, 16),
		app:    a,
		path:   r.URL.Path,
	}
	s.maxRouteIdx.Store(math.MaxInt32)
	// Store the stream-bearing context on s so nested Async calls inherit it.
	s.ctx = context.WithValue(cctx, streamKey{}, s)
	return s, s.ctx
}

func (s *deferStream) setMaxRouteIdx(maxIdx int) {
	limit := int32(maxIdx)
	for {
		cur := s.maxRouteIdx.Load()
		if limit >= cur {
			return
		}
		if s.maxRouteIdx.CompareAndSwap(cur, limit) {
			return
		}
	}
}

func (s *deferStream) allowFrame(frame deferFrame) bool {
	return int32(frame.routeIdx) <= s.maxRouteIdx.Load()
}

// Async schedules fn on a request-scoped goroutine and returns a Defer[T]
// handle that serializes as {"$defer": id} and streams its resolution.
func Async[T any](ctx context.Context, fn func(context.Context) (T, error)) Defer[T] {
	s, ok := ctx.Value(streamKey{}).(*deferStream)
	if !ok {
		panic("arc.Async called outside an arc loader context")
	}
	id := s.nextID.Add(1)
	source := callerSource(2)
	route, _ := ctx.Value(routeKey{}).(string)
	routeIdx, _ := ctx.Value(routeIdxKey{}).(int)
	cancelParent, ok := ctx.Value(routeCancelCtxKey{}).(context.Context)
	if !ok || cancelParent == nil {
		cancelParent = s.ctx
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		asyncCtx := context.Context(valueOnlyContext{cancelParent: cancelParent, values: ctx})
		var finish func(error)
		if s.app != nil && s.app.hooks.OnDefer != nil {
			var nextCtx context.Context
			nextCtx, finish = s.app.hooks.OnDefer(asyncCtx, DeferEvent{
				RouteID: route,
				ID:      id,
				Path:    s.path,
			})
			if nextCtx != nil {
				asyncCtx = nextCtx
			}
		}
		var (
			val T
			err error
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = &panicError{value: r, stack: debug.Stack()}
				}
				if finish != nil {
					finish(err)
				}
			}()
			val, err = fn(asyncCtx)
		}()

		frame := deferFrame{Kind: "defer", ID: id, OK: err == nil, routeIdx: routeIdx}
		if !s.allowFrame(frame) {
			return
		}
		if err != nil {
			frame.Error, frame.Dev = s.reportFailure(cancelParent, id, route, source, err)
		} else {
			frame.Value = val
		}

		select {
		case s.frames <- frame:
		case <-cancelParent.Done():
		case <-s.ctx.Done():
		}
	}()
	return Defer[T]{id: id}
}

// reportFailure logs a failed deferred value and returns what the client gets:
// in dev mode the real message and the failure details, otherwise a generic
// message only.
func (s *deferStream) reportFailure(cancelParent context.Context, id int64, route, source string, err error) (string, *failure) {
	if errors.Is(err, context.Canceled) && (s.ctx.Err() != nil || cancelParent.Err() != nil) {
		return "deferred load failed", nil
	}
	f := describeFailure(err)
	f.Source = source
	f.Route = route
	attrs := []any{"path", s.path, "route", route, "id", id, "source", source, "error", f.Message}
	if f.Location != "" {
		attrs = append(attrs, "location", f.Location)
	}
	if f.Stack != "" {
		attrs = append(attrs, "stack", f.Stack)
	}
	s.app.logger.ErrorContext(s.ctx, "arc: deferred value failed", attrs...)
	if s.app.devMode() {
		f = withSnippet(f)
		return f.Message, &f
	}
	return "deferred load failed", nil
}

func (s *deferStream) closeWhenDone() {
	go func() {
		s.wg.Wait()
		close(s.frames)
	}()
}

func (s *deferStream) abort() {
	s.cancel()
	s.wg.Wait()
}
