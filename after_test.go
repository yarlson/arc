package arc_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

type afterCtxKey struct{}

func TestAfterRunsStrictlyAfterHandlerPreservesValuesAndDetachesFromRequestCancel(t *testing.T) {
	var afterStarted atomic.Bool
	var ranBeforeMiddlewareReturn atomic.Bool
	mwAfterDone := make(chan struct{})
	taskDone := make(chan struct{})
	releaseTask := make(chan struct{})
	var gotVal string
	var gotCtxErr error

	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()

	obsMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), afterCtxKey{}, "req-123")
			arc.After(ctx, func(bg context.Context) {
				close(mwAfterDone)
			})
			next.ServeHTTP(w, r.WithContext(ctx))
			if afterStarted.Load() {
				ranBeforeMiddlewareReturn.Store(true)
			}
		})
	}

	app := arc.New(arc.WithMiddleware(obsMW))
	arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		arc.After(ctx, nil) // nil fn must be a safe no-op
		arc.After(ctx, func(bg context.Context) {
			afterStarted.Store(true)
			<-releaseTask
			gotVal, _ = bg.Value(afterCtxKey{}).(string)
			gotCtxErr = bg.Err()
			close(taskDone)
		})
		return map[string]string{"ok": "yes"}, nil
	})

	req := httptest.NewRequest("GET", "http://example.com/", nil).WithContext(reqCtx)
	req.Header.Set("Accept", "application/x-ndjson")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	// Handler returned without waiting for releaseTask!
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if ranBeforeMiddlewareReturn.Load() {
		t.Fatal("arc.After task started before HTTP handler returned")
	}

	// Cancel the HTTP request context (simulating client disconnect) before releasing the task.
	cancelReq()
	close(releaseTask)

	if err := app.Wait(context.Background()); err != nil {
		t.Fatalf("Wait returned error: %v", err)
	}
	<-mwAfterDone
	<-taskDone
	if gotVal != "req-123" {
		t.Fatalf("expected preserved request context value req-123, got %q", gotVal)
	}
	if gotCtxErr != nil {
		t.Fatalf("expected background context detached from request cancel, got err=%v", gotCtxErr)
	}
}

func TestAfterHandlesActionsNestedTasksAndPanicRecovery(t *testing.T) {
	var logs bytes.Buffer
	nestedDone := make(chan struct{})

	app := arc.New(arc.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	arc.Action(app, "audit.write", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		arc.After(ctx, func(bg context.Context) {
			arc.After(bg, func(inner context.Context) {
				close(nestedDone)
			})
		})
		arc.After(ctx, func(bg context.Context) {
			panic("after boom")
		})
		return struct{}{}, nil
	})

	req := httptest.NewRequest("POST", "http://example.com/_arc/action/audit.write?token=secret-query", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := app.Wait(context.Background()); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	<-nestedDone

	logged := logs.String()
	for _, want := range []string{"arc: after task panicked", "after boom", "path=/_arc/action/audit.write", "after_test.go:"} {
		if !strings.Contains(logged, want) {
			t.Errorf("log missing %q:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "secret-query") {
		t.Errorf("log leaked query string:\n%s", logged)
	}
}

func TestAfterWaitTimeoutCancelsBackgroundContextAndPanicsOutsideArcRequest(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})

	app := arc.New()
	arc.Page(app, "/hang", "hang", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		arc.After(ctx, func(bg context.Context) {
			close(started)
			<-bg.Done()
			close(canceled)
		})
		return struct{}{}, nil
	})

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/hang", nil))
	<-started

	waitCtx, cancelWait := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelWait()
	err := app.Wait(waitCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded from Wait, got %v", err)
	}
	<-canceled

	// Calling arc.After outside an arc request must panic.
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic calling arc.After outside arc request")
		}
	}()
	arc.After(context.Background(), func(context.Context) {})
}
