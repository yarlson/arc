package arc

import (
	"context"
	"fmt"
	"math"
	"runtime/debug"
	"sync"
	"time"
)

type afterTask struct {
	fn       func(context.Context)
	values   context.Context
	source   string
	routeIdx int
}

type afterQueue struct {
	app         *App
	path        string
	mu          sync.Mutex
	tasks       []afterTask
	maxRouteIdx int
	ran         bool
}

type afterQueueKey struct{}

// afterContext pairs the background cancellation lifetime of afterTracker with
// request context values while hiding internal loader stream keys so arc.Async
// cannot touch a closed deferStream from a post-response task.
type afterContext struct {
	cancelParent context.Context
	values       context.Context
}

func (c afterContext) Deadline() (time.Time, bool) { return c.cancelParent.Deadline() }
func (c afterContext) Done() <-chan struct{}       { return c.cancelParent.Done() }
func (c afterContext) Err() error                  { return c.cancelParent.Err() }
func (c afterContext) Value(key any) any {
	switch key.(type) {
	case streamKey, routeKey, routeIdxKey, routeCancelCtxKey:
		return nil
	}
	return c.values.Value(key)
}

type afterTracker struct {
	mu     sync.Mutex
	active int
	idle   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
}

func newAfterTracker() *afterTracker {
	ctx, cancel := context.WithCancel(context.Background())
	return &afterTracker{
		ctx:    ctx,
		cancel: cancel,
	}
}

func (t *afterTracker) add(n int) context.Context {
	t.mu.Lock()
	if t.active == 0 {
		if t.ctx == nil || t.ctx.Err() != nil {
			t.ctx, t.cancel = context.WithCancel(context.Background())
		}
		t.idle = make(chan struct{})
	}
	t.active += n
	ctx := t.ctx
	t.mu.Unlock()
	return ctx
}

func (t *afterTracker) done() {
	t.mu.Lock()
	t.active--
	if t.active == 0 && t.idle != nil {
		close(t.idle)
		t.idle = nil
	}
	t.mu.Unlock()
}

func (t *afterTracker) cancelAll() {
	t.mu.Lock()
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *afterTracker) wait(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		t.mu.Lock()
		if t.active == 0 {
			t.mu.Unlock()
			return nil
		}
		ch := t.idle
		t.mu.Unlock()

		select {
		case <-ch:
		case <-ctx.Done():
			t.mu.Lock()
			if t.active == 0 {
				t.mu.Unlock()
				return nil
			}
			cancel := t.cancel
			t.mu.Unlock()
			if cancel != nil {
				cancel()
			}
			return ctx.Err()
		}
	}
}

func newAfterQueue(app *App, path string) *afterQueue {
	return &afterQueue{
		app:         app,
		path:        path,
		maxRouteIdx: math.MaxInt,
	}
}

func (q *afterQueue) setMaxRouteIdx(maxIdx int) {
	q.mu.Lock()
	if maxIdx < q.maxRouteIdx {
		q.maxRouteIdx = maxIdx
	}
	q.mu.Unlock()
}

func (q *afterQueue) enqueue(task afterTask) {
	q.mu.Lock()
	if task.routeIdx > q.maxRouteIdx {
		q.mu.Unlock()
		return
	}
	if !q.ran {
		q.tasks = append(q.tasks, task)
		q.mu.Unlock()
		return
	}
	parentCtx := q.app.after.add(1)
	q.mu.Unlock()
	go q.app.runAfterTask(q, parentCtx, task)
}

func (q *afterQueue) flush() {
	q.mu.Lock()
	q.ran = true
	var ready []afterTask
	for _, task := range q.tasks {
		if task.routeIdx <= q.maxRouteIdx {
			ready = append(ready, task)
		}
	}
	q.tasks = nil
	if len(ready) == 0 {
		q.mu.Unlock()
		return
	}
	parentCtx := q.app.after.add(len(ready))
	q.mu.Unlock()
	for _, task := range ready {
		go q.app.runAfterTask(q, parentCtx, task)
	}
}

func (a *App) runAfterTask(q *afterQueue, parentCtx context.Context, task afterTask) {
	defer a.after.done()
	taskCtx := afterContext{
		cancelParent: parentCtx,
		values:       task.values,
	}
	defer func() {
		if rec := recover(); rec != nil {
			stack := debug.Stack()
			attrs := []any{
				"path", q.path,
				"error", fmt.Sprintf("panic: %v", rec),
			}
			if task.source != "" {
				attrs = append(attrs, "source", task.source)
			}
			if loc := panicSite(stack); loc != "" {
				attrs = append(attrs, "location", loc)
			}
			attrs = append(attrs, "stack", string(stack))
			a.logger.ErrorContext(taskCtx, "arc: after task panicked", attrs...)
		}
	}()
	task.fn(taskCtx)
}

// After schedules fn to run in a tracked background goroutine after the current
// HTTP handler returns. The context passed to fn preserves request context
// values (such as trace spans or request IDs) while remaining detached from
// HTTP client disconnects; it is canceled only if App.Wait times out during
// shutdown. Passing a nil fn is a no-op. Calling After outside an arc request
// context panics.
func After(ctx context.Context, fn func(context.Context)) {
	if fn == nil {
		return
	}
	q, ok := ctx.Value(afterQueueKey{}).(*afterQueue)
	if !ok || q == nil {
		panic("arc.After must be called inside an arc request context")
	}
	routeIdx := -1
	if idx, ok := ctx.Value(routeIdxKey{}).(int); ok {
		routeIdx = idx
	}
	q.enqueue(afterTask{
		fn:       fn,
		values:   context.WithoutCancel(ctx),
		source:   callerSource(2),
		routeIdx: routeIdx,
	})
}

// Wait blocks until all tracked arc.After tasks finish or ctx is done.
// If ctx expires before all tasks complete, Wait cancels the shared background
// context passed to running tasks and returns ctx.Err().
func (a *App) Wait(ctx context.Context) error {
	return a.after.wait(ctx)
}
