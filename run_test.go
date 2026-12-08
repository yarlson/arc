package arc_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

// listenNotifyHandler captures the bound address logged by RunContext so tests
// synchronize deterministically without sleeps or port races.
type listenNotifyHandler struct {
	addrCh chan string
}

func (h *listenNotifyHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *listenNotifyHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "arc: listening" {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "addr" {
				select {
				case h.addrCh <- a.Value.String():
				default:
				}
				return false
			}
			return true
		})
	}
	return nil
}
func (h *listenNotifyHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *listenNotifyHandler) WithGroup(string) slog.Handler      { return h }

func TestRunContextDrainsActiveRequestAndAfterTasksGracefully(t *testing.T) {
	addrCh := make(chan string, 1)
	inLoader := make(chan struct{})
	releaseLoader := make(chan struct{})
	afterStarted := make(chan struct{})
	releaseAfter := make(chan struct{})
	afterDone := make(chan struct{})

	app := arc.New(
		arc.WithLogger(slog.New(&listenNotifyHandler{addrCh: addrCh})),
		arc.WithShutdownTimeout(5*time.Second),
	)
	arc.Page(app, "/slow", "slow", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]string, error) {
		arc.After(ctx, func(bg context.Context) {
			close(afterStarted)
			<-releaseAfter
			close(afterDone)
		})
		close(inLoader)
		<-releaseLoader
		return map[string]string{"done": "ok"}, nil
	})

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- app.RunContext(runCtx, "127.0.0.1:0")
	}()

	addr := <-addrCh

	// Start an in-flight HTTP request and wait until it is executing inside the loader.
	respCh := make(chan *http.Response, 1)
	errCh := make(chan error, 1)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	go func() {
		req, _ := http.NewRequest("GET", "http://"+addr+"/slow", nil)
		req.Header.Set("Accept", "application/x-ndjson")
		resp, err := client.Do(req)
		if err != nil {
			errCh <- err
			return
		}
		respCh <- resp
	}()

	<-inLoader

	// Trigger graceful shutdown while request is in flight.
	cancelRun()

	// Release loader -> HTTP request must finish cleanly with 200 OK.
	close(releaseLoader)

	select {
	case err := <-errCh:
		t.Fatalf("in-flight HTTP request failed during graceful shutdown: %v", err)
	case resp := <-respCh:
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"done":"ok"`) {
			t.Fatalf("unexpected in-flight response: %d %s", resp.StatusCode, body)
		}
	}

	// After task must start after handler returns, and RunContext must wait for it before returning nil.
	<-afterStarted
	select {
	case err := <-runDone:
		t.Fatalf("RunContext returned before arc.After finished: %v", err)
	default:
	}

	close(releaseAfter)
	<-afterDone

	if err := <-runDone; err != nil {
		t.Fatalf("RunContext expected nil on clean drain, got %v", err)
	}
}

func TestRunContextBindErrorAndShutdownTimeout(t *testing.T) {
	// 1. Bind error returns immediately.
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()

	app1 := arc.New(arc.WithLogger(slog.New(slog.DiscardHandler)))
	if err := app1.RunContext(context.Background(), occupied.Addr().String()); err == nil {
		t.Fatal("expected bind error on occupied port")
	}

	// 2. Shutdown timeout cancels stuck arc.After task and returns DeadlineExceeded.
	addrCh := make(chan string, 1)
	afterStarted := make(chan struct{})
	afterCanceled := make(chan struct{})

	app2 := arc.New(
		arc.WithLogger(slog.New(&listenNotifyHandler{addrCh: addrCh})),
		arc.WithShutdownTimeout(30*time.Millisecond),
	)
	arc.Page(app2, "/stuck-after", "stuck", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		arc.After(ctx, func(bg context.Context) {
			close(afterStarted)
			<-bg.Done()
			close(afterCanceled)
		})
		return struct{}{}, nil
	})

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- app2.RunContext(runCtx, "127.0.0.1:0")
	}()

	addr := <-addrCh
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://" + addr + "/stuck-after")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	<-afterStarted
	cancelRun()

	err = <-runDone
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on shutdown timeout, got %v", err)
	}
	<-afterCanceled
}

func TestRunContextHandlerTimeoutAndAlreadyCanceledContext(t *testing.T) {
	// 1. Already-canceled context returns nil without binding an occupied port.
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	app0 := arc.New(arc.WithLogger(slog.New(slog.DiscardHandler)))
	if err := app0.RunContext(canceledCtx, occupied.Addr().String()); err != nil {
		t.Fatalf("expected nil for already-canceled context, got %v", err)
	}

	// 2. Stuck HTTP handler past WithShutdownTimeout triggers forced connection context cancel and returns DeadlineExceeded.
	addrCh := make(chan string, 1)
	inHandler := make(chan struct{})
	handlerCanceled := make(chan struct{})

	app := arc.New(
		arc.WithLogger(slog.New(&listenNotifyHandler{addrCh: addrCh})),
		arc.WithShutdownTimeout(30*time.Millisecond),
	)
	app.Handle("GET /hang", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inHandler)
		<-r.Context().Done()
		close(handlerCanceled)
	}))

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- app.RunContext(runCtx, "127.0.0.1:0")
	}()

	addr := <-addrCh
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	go func() {
		resp, err := client.Get("http://" + addr + "/hang")
		if err == nil {
			resp.Body.Close()
		}
	}()

	<-inHandler
	cancelRun()

	err = <-runDone
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded for stuck HTTP handler, got %v", err)
	}
	<-handlerCanceled
}
