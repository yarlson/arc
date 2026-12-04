package arc_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yarlson/arc"
)

type spanKey struct{}

func TestHooksObserveLoadersActionsAndParentedDefers(t *testing.T) {
	var (
		mu             sync.Mutex
		loaderEvents   []string
		deferParents   []string
		actionEvents   []string
		deferErrors    []error
		actionErrSeen  error
	)

	app := arc.New(
		arc.WithLogger(slog.New(slog.DiscardHandler)),
		arc.WithHooks(arc.Hooks{
			OnLoader: func(ctx context.Context, e arc.LoaderEvent) (context.Context, func(error)) {
				spanCtx := context.WithValue(ctx, spanKey{}, "loader:"+e.RouteID)
				return spanCtx, func(err error) {
					mu.Lock()
					loaderEvents = append(loaderEvents, e.RouteID)
					mu.Unlock()
				}
			},
			OnDefer: func(ctx context.Context, e arc.DeferEvent) (context.Context, func(error)) {
				parent, _ := ctx.Value(spanKey{}).(string)
				mu.Lock()
				deferParents = append(deferParents, parent+"->"+e.RouteID)
				mu.Unlock()
				return ctx, func(err error) {
					mu.Lock()
					deferErrors = append(deferErrors, err)
					mu.Unlock()
				}
			},
			OnAction: func(ctx context.Context, e arc.ActionEvent) (context.Context, func(error)) {
				spanCtx := context.WithValue(ctx, spanKey{}, "action:"+e.Name)
				return spanCtx, func(err error) {
					mu.Lock()
					actionEvents = append(actionEvents, e.Name)
					actionErrSeen = err
					mu.Unlock()
				}
			},
		}),
	)

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, nil
	})
	arc.Page(app, "/items", "items", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"ok": arc.Async(ctx, func(ctx context.Context) (string, error) {
				span, _ := ctx.Value(spanKey{}).(string)
				return span, nil
			}),
			"bad": arc.Async(ctx, func(ctx context.Context) (string, error) {
				return "", errors.New("defer boom")
			}),
		}, nil
	}, arc.Parent(root))

	arc.Action(app, "items.save", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (string, error) {
		span, _ := ctx.Value(spanKey{}).(string)
		if span != "action:items.save" {
			return "", errors.New("missing action span")
		}
		return span, arc.ActionError("nope")
	})

	// 1. Loader + Defer hooks
	req := httptest.NewRequest("GET", "http://example.com/items", nil)
	req.Header.Set("Accept", "application/x-ndjson")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"loader:items"`) {
		t.Fatalf("expected hooked context value in defer result: %d %s", rec.Code, rec.Body.String())
	}

	mu.Lock()
	gotLoaders := append([]string(nil), loaderEvents...)
	gotDeferParents := append([]string(nil), deferParents...)
	gotDeferErrors := append([]error(nil), deferErrors...)
	mu.Unlock()

	if len(gotLoaders) != 2 {
		t.Fatalf("expected 2 loader hook completions (root, items), got %v", gotLoaders)
	}
	if len(gotDeferParents) != 2 || gotDeferParents[0] != "loader:items->items" || gotDeferParents[1] != "loader:items->items" {
		t.Fatalf("expected deferred spans parented under loader:items, got %v", gotDeferParents)
	}
	var sawNil, sawErr bool
	for _, err := range gotDeferErrors {
		if err == nil {
			sawNil = true
		} else if err.Error() == "defer boom" {
			sawErr = true
		}
	}
	if !sawNil || !sawErr {
		t.Fatalf("expected one nil and one 'defer boom' in OnDefer finish callbacks, got %v", gotDeferErrors)
	}

	// 2. Action hook
	actReq := httptest.NewRequest("POST", "http://example.com/_arc/action/items.save", strings.NewReader(`{}`))
	actReq.Header.Set("Content-Type", "application/json")
	actReq.Header.Set("Accept", "application/x-ndjson")
	actReq.Header.Set("Sec-Fetch-Site", "same-origin")
	actRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(actRec, actReq)

	mu.Lock()
	gotActions := append([]string(nil), actionEvents...)
	gotActErr := actionErrSeen
	mu.Unlock()

	if len(gotActions) != 1 || gotActions[0] != "items.save" {
		t.Fatalf("expected action hook for items.save, got %v", gotActions)
	}
	var ue *arc.UserError
	if !errors.As(gotActErr, &ue) || ue.Message != "nope" {
		t.Fatalf("expected UserError in OnAction finish callback, got %v", gotActErr)
	}
}

func TestLoaderHookCancelDoesNotAbortAsyncAndReportsPanics(t *testing.T) {
	gate := make(chan struct{})
	var (
		mu             sync.Mutex
		loaderErrs     []error
		actionPanicErr error
	)

	app := arc.New(
		arc.WithLogger(slog.New(slog.DiscardHandler)),
		arc.WithHooks(arc.Hooks{
			OnLoader: func(ctx context.Context, e arc.LoaderEvent) (context.Context, func(error)) {
				lctx, cancel := context.WithCancel(ctx)
				lctx = context.WithValue(lctx, spanKey{}, "span:"+e.RouteID)
				return lctx, func(err error) {
					cancel()
					mu.Lock()
					loaderErrs = append(loaderErrs, err)
					mu.Unlock()
				}
			},
			OnAction: func(ctx context.Context, e arc.ActionEvent) (context.Context, func(error)) {
				return ctx, func(err error) {
					mu.Lock()
					actionPanicErr = err
					mu.Unlock()
				}
			},
		}),
	)

	arc.Page(app, "/async", "async", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		return map[string]any{
			"later": arc.Async(ctx, func(ctx context.Context) (string, error) {
				<-gate
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				span, _ := ctx.Value(spanKey{}).(string)
				return span, nil
			}),
		}, nil
	})
	arc.Action(app, "boom", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		panic("action crash")
	})

	// Close gate asynchronously after loader returns and OnLoader's cancel() has run.
	go func() {
		for {
			mu.Lock()
			done := len(loaderErrs) > 0
			mu.Unlock()
			if done {
				close(gate)
				return
			}
		}
	}()

	req := httptest.NewRequest("GET", "http://example.com/async", nil)
	req.Header.Set("Accept", "application/x-ndjson")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"value":"span:async"`) {
		t.Fatalf("OnLoader cancel aborted arc.Async or lost span value:\n%s", rec.Body.String())
	}

	actReq := httptest.NewRequest("POST", "http://example.com/_arc/action/boom", strings.NewReader(`{}`))
	actReq.Header.Set("Content-Type", "application/json")
	actReq.Header.Set("Accept", "application/x-ndjson")
	actReq.Header.Set("Sec-Fetch-Site", "same-origin")
	app.Handler().ServeHTTP(httptest.NewRecorder(), actReq)

	mu.Lock()
	gotPanic := actionPanicErr
	mu.Unlock()
	if gotPanic == nil || !strings.Contains(gotPanic.Error(), "action crash") {
		t.Fatalf("expected action panic error in OnAction finish, got %v", gotPanic)
	}
}
