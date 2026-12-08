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

func TestAfterEdgeCasesAsyncIsolationWaitReuseAndParentFailureSuppression(t *testing.T) {
	t.Run("calling arc.Async inside arc.After recovers cleanly instead of crashing closed stream", func(t *testing.T) {
		var logs bytes.Buffer
		app := arc.New(arc.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
		arc.Page(app, "/", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
			arc.After(ctx, func(bg context.Context) {
				_ = arc.Async(bg, func(context.Context) (string, error) { return "x", nil })
			})
			return struct{}{}, nil
		})
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/", nil))
		if err := app.Wait(context.Background()); err != nil {
			t.Fatalf("Wait: %v", err)
		}
		if !strings.Contains(logs.String(), "arc: after task panicked") || !strings.Contains(logs.String(), "arc.Async called outside an arc loader context") {
			t.Fatalf("expected recovered arc.Async panic in log:\n%s", logs.String())
		}
	})

	t.Run("App remains reusable with fresh background context after Wait timeout drains", func(t *testing.T) {
		started := make(chan struct{})
		canceled := make(chan struct{})
		secondErr := make(chan error, 1)

		app := arc.New()
		arc.Page(app, "/first", "first", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
			arc.After(ctx, func(bg context.Context) {
				close(started)
				<-bg.Done()
				close(canceled)
			})
			return struct{}{}, nil
		})
		arc.Page(app, "/second", "second", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
			arc.After(ctx, func(bg context.Context) {
				secondErr <- bg.Err()
			})
			return struct{}{}, nil
		})

		app.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://example.com/first", nil))
		<-started
		waitCtx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()
		if err := app.Wait(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
		<-canceled
		if err := app.Wait(context.Background()); err != nil {
			t.Fatalf("drain after cancel: %v", err)
		}

		// Subsequent request must receive a fresh, uncanceled context.
		app.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://example.com/second", nil))
		if err := app.Wait(context.Background()); err != nil {
			t.Fatalf("second Wait: %v", err)
		}
		if err := <-secondErr; err != nil {
			t.Fatalf("second arc.After task received poisoned context: %v", err)
		}
	})

	t.Run("ancestor layout failure suppresses child loader arc.After while keeping middleware arc.After", func(t *testing.T) {
		childQueued := make(chan struct{})
		var childAfterRan atomic.Bool
		var mwAfterRan atomic.Bool

		app := arc.New(arc.WithMiddleware(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				arc.After(r.Context(), func(bg context.Context) {
					mwAfterRan.Store(true)
				})
				next.ServeHTTP(w, r)
			})
		}))
		root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
			<-childQueued
			return struct{}{}, arc.Unauthorized("denied")
		})
		arc.Page(app, "/secret", "secret", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
			arc.After(ctx, func(bg context.Context) {
				childAfterRan.Store(true)
			})
			close(childQueued)
			return struct{}{}, nil
		}, arc.Parent(root))

		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "http://example.com/secret", nil))
		if err := app.Wait(context.Background()); err != nil {
			t.Fatalf("Wait: %v", err)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
		if childAfterRan.Load() {
			t.Fatal("child loader arc.After must not run when ancestor layout failed")
		}
		if !mwAfterRan.Load() {
			t.Fatal("middleware arc.After should still run")
		}
	})
}
