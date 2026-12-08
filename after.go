package arc

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
)

type afterTask struct {
	fn     func(context.Context)
	values context.Context
	source string
}

type afterQueue struct {
	app   *App
	path  string
	mu    sync.Mutex
	tasks []afterTask
	ran   bool
}

type afterQueueKey struct{}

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

func (t *afterTracker) add(n int) {
	t.mu.Lock()
	if t.active == 0 {
		t.idle = make(chan struct{})
	}
	t.active += n
	t.mu.Unlock()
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
			t.cancel()
			return ctx.Err()
		}
	}
}

func (q *afterQueue) enqueue(task afterTask) {
	q.mu.Lock()
	if !q.ran {
		q.tasks = append(q.tasks, task)
		q.mu.Unlock()
		return
	}
	q.mu.Unlock()
	q.app.after.add(1)
	go q.app.runAfterTask(q, task)
}

func (q *afterQueue) flush() {
	q.mu.Lock()
	q.ran = true
	tasks := q.tasks
	q.tasks = nil
	q.mu.Unlock()
	if len(tasks) == 0 {
		return
	}
	q.app.after.add(len(tasks))
	for _, task := range tasks {
		go q.app.runAfterTask(q, task)
	}
}

func (a *App) runAfterTask(q *afterQueue, task afterTask) {
	defer a.after.done()
	taskCtx := valueOnlyContext{
		cancelParent: a.after.ctx,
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
	q.enqueue(afterTask{
		fn:     fn,
		values: ctx,
		source: callerSource(2),
	})
}

// Wait blocks until all tracked arc.After tasks finish or ctx is done.
// If ctx expires before all tasks complete, Wait cancels the shared background
// context passed to running tasks and returns ctx.Err().
func (a *App) Wait(ctx context.Context) error {
	return a.after.wait(ctx)
}
