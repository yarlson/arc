package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	pollInterval     = 300 * time.Millisecond
	parkTimeout      = 30 * time.Second
	appStartTimeout  = 15 * time.Second
	appStopTimeout   = 3 * time.Second
	eventBufferSize  = 16
	shutdownDeadline = 3 * time.Second
)

func runDev(ctx context.Context, args []string) error {
	var p project
	fs := flag.NewFlagSet("arc dev", flag.ContinueOnError)
	p.registerFlags(fs)
	addr := fs.String("addr", "127.0.0.1:8080", "address the browser connects to; dev mode exposes error details, so bind other interfaces only on trusted networks")
	vitePort := fs.Int("vite-port", 5173, "loopback port of the Vite dev server; the browser reaches Vite through -addr")
	if err := fs.Parse(args); err != nil {
		return err
	}

	watchRoot, err := moduleRoot(p.pkg)
	if err != nil {
		return err
	}
	workDir, err := os.MkdirTemp("", "arc-dev-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var outMu sync.Mutex
	logger := log.New(&prefixWriter{mu: &outMu, w: os.Stderr, prefix: "[arc]  "}, "", 0)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	sup := newSupervisor()
	sup.vite = &url.URL{Scheme: "http", Host: "localhost:" + strconv.Itoa(*vitePort)}
	srv := &http.Server{
		Handler:           sup,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			cancel(err)
		}
	}()
	defer func() {
		shutdownCtx, done := context.WithTimeout(context.Background(), shutdownDeadline)
		defer done()
		_ = srv.Shutdown(shutdownCtx)
	}()

	publicOrigin := "http://localhost:" + portOf(ln.Addr())
	// The app loads Vite modules from this path on its own origin, so pages
	// also work from another device when -addr binds a LAN interface.
	const viteBase = "/_arc/vite"
	viteOut := &prefixWriter{mu: &outMu, w: os.Stderr, prefix: "[vite] "}
	if err := startVite(ctx, cancel, p, *vitePort, publicOrigin, viteOut); err != nil {
		return err
	}

	d := &devServer{
		project:   p,
		sup:       sup,
		workDir:   workDir,
		devOrigin: viteBase,
		appOut:    &prefixWriter{mu: &outMu, w: os.Stderr, prefix: "[go]   "},
		log:       logger,
	}
	defer d.stopApp()

	files, err := scanGoFiles(watchRoot)
	if err != nil {
		return err
	}
	d.rebuild(ctx)
	logger.Printf("open %s (watching %s)", publicOrigin, watchRoot)

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			if err := context.Cause(ctx); !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		case <-ticker.C:
		}
		current, err := scanGoFiles(watchRoot)
		if err != nil {
			logger.Printf("watch: %v", err)
			continue
		}
		// Rebuild after one quiet poll, so that a burst of saves builds once.
		if !maps.Equal(current, files) {
			files = current
			dirty = true
			continue
		}
		if dirty {
			dirty = false
			d.rebuild(ctx)
		}
	}
}

func portOf(addr net.Addr) string {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return strconv.Itoa(tcp.Port)
	}
	return ""
}

// moduleRoot returns the directory of the go.mod that contains pkg.
func moduleRoot(pkg string) (string, error) {
	dir, err := filepath.Abs(pkg)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod found above %s", pkg)
		}
		dir = parent
	}
}

func startVite(ctx context.Context, cancel context.CancelCauseFunc, p project, port int, publicOrigin string, out io.Writer) error {
	vite, err := p.nodeBin("vite")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, vite, "--port", strconv.Itoa(port), "--strictPort")
	cmd.Dir = p.web
	cmd.Env = append(os.Environ(), "ARC_SKIP_TYPEGEN=1", "ARC_GO_ORIGIN="+publicOrigin, "ARC_PUBLIC_ORIGIN="+publicOrigin)
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = appStopTimeout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start vite: %w", err)
	}
	go func() {
		err := cmd.Wait()
		if ctx.Err() == nil {
			cancel(fmt.Errorf("vite exited: %v", err))
		}
	}()
	return nil
}

// fileStamp identifies one version of a watched file.
type fileStamp struct {
	modTime time.Time
	size    int64
}

// scanGoFiles returns the Go sources (without tests), go.mod, and go.sum below
// root. It skips node_modules and hidden directories.
func scanGoFiles(root string) (map[string]fileStamp, error) {
	files := make(map[string]fileStamp)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != root && (name == "node_modules" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		watched := name == "go.mod" || name == "go.sum" ||
			(strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go"))
		if !watched {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files[path] = fileStamp{modTime: info.ModTime(), size: info.Size()}
		return nil
	})
	return files, err
}

// devServer rebuilds and restarts the app. Only the watch loop calls its methods.
type devServer struct {
	project
	sup     *supervisor
	workDir string
	// devOrigin is the -dev value for the app: the same-origin Vite base path.
	devOrigin string
	appOut    io.Writer
	log       *log.Logger
	app       *appProcess
	builds    int
}

func (d *devServer) rebuild(ctx context.Context) {
	start := time.Now()
	d.sup.broadcast(devEvent{Type: "building"})
	d.builds++
	generation := strconv.Itoa(d.builds)
	binary := filepath.Join(d.workDir, exeName("app-"+strconv.Itoa(d.builds)))
	if err := buildHostApp(ctx, d.pkg, binary); err != nil {
		d.fail(ctx, err)
		return
	}
	types, err := generateTypes(ctx, binary)
	if err != nil {
		_ = os.Remove(binary)
		d.fail(ctx, err)
		return
	}
	if wrote, err := writeIfChanged(d.typesPath(), types); err != nil {
		_ = os.Remove(binary)
		d.fail(ctx, err)
		return
	} else if wrote {
		d.log.Printf("updated %s", d.typesPath())
	}

	d.sup.setStopped()
	previous := d.app
	d.stopApp()
	if previous != nil {
		_ = os.Remove(previous.binary)
	}
	app, err := d.startApp(ctx, binary, generation)
	if err != nil {
		_ = os.Remove(binary)
		d.fail(ctx, err)
		return
	}
	d.app = app
	d.sup.setRunning(app.url, generation)
	d.sup.broadcast(devEvent{Type: "reload"})
	d.log.Printf("app ready in %s", time.Since(start).Round(time.Millisecond))
}

func (d *devServer) fail(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	d.log.Printf("%v", err)
	d.sup.setError(err.Error())
	d.sup.broadcast(devEvent{Type: "error", Message: err.Error()})
}

func (d *devServer) stopApp() {
	if d.app != nil {
		d.app.stop()
		d.app = nil
	}
}

func (d *devServer) startApp(ctx context.Context, binary, generation string) (*appProcess, error) {
	addr, err := freeLoopbackAddr()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(binary, "-addr", addr, "-dev", d.devOrigin)
	cmd.Env = append(os.Environ(), "ARC_DEV_GENERATION="+generation)
	cmd.Stdout = d.appOut
	cmd.Stderr = d.appOut
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start app: %w", err)
	}
	app := &appProcess{
		cmd:    cmd,
		binary: binary,
		url:    &url.URL{Scheme: "http", Host: addr},
		done:   make(chan struct{}),
	}
	go func() {
		app.err = cmd.Wait()
		close(app.done)
		if !app.stopping.Load() {
			msg := fmt.Sprintf("app exited: %v", app.err)
			d.log.Print(msg)
			d.sup.setStopped()
			d.sup.setError(msg)
			d.sup.broadcast(devEvent{Type: "error", Message: msg})
		}
	}()
	if err := waitListening(ctx, addr, app.done); err != nil {
		app.stop()
		return nil, err
	}
	return app, nil
}

func freeLoopbackAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}

// waitListening polls addr until the app accepts connections, exits, or times out.
func waitListening(ctx context.Context, addr string, exited <-chan struct{}) error {
	deadline := time.NewTimer(appStartTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			return conn.Close()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-exited:
			return errors.New("app exited before it listened (does it accept -addr and -dev?)")
		case <-deadline.C:
			return fmt.Errorf("app did not listen on %s within %s (does it accept -addr?)", addr, appStartTimeout)
		case <-tick.C:
		}
	}
}

type appProcess struct {
	cmd      *exec.Cmd
	binary   string
	url      *url.URL
	done     chan struct{}
	err      error
	stopping atomic.Bool
}

func (p *appProcess) stop() {
	p.stopping.Store(true)
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
	case <-time.After(appStopTimeout):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

type devEvent struct {
	Type    string `json:"type"`
	Message string `json:"message,omitempty"`
	// Generation identifies the running build. Pages compare it with the
	// build that served them, so a reload missed while offline still happens.
	Generation string `json:"generation,omitempty"`
}

// supervisor is the HTTP handler the browser talks to. It forwards requests to
// the current app process, holds them while the app restarts, and streams
// rebuild events to the browser on /_arc/dev/events.
type supervisor struct {
	mu      sync.Mutex
	running bool
	target  *url.URL
	// generation identifies the build of the running app; "" before the first start.
	generation string
	buildErr   string
	// changed is closed and replaced on every state change, to wake parked requests.
	changed     chan struct{}
	subscribers map[chan devEvent]struct{}
	parkTimeout time.Duration
	// vite is the Vite dev server. Requests for Vite modules and the HMR
	// websocket go there, so the browser uses one origin. Nil disables it.
	vite *url.URL
}

func newSupervisor() *supervisor {
	return &supervisor{
		changed:     make(chan struct{}),
		subscribers: make(map[chan devEvent]struct{}),
		parkTimeout: parkTimeout,
	}
}

func (s *supervisor) update(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *supervisor) setRunning(target *url.URL, generation string) {
	s.update(func() {
		s.running = true
		s.target = target
		s.generation = generation
		s.buildErr = ""
	})
}

// setStopped marks the app as down while it restarts or after it exits. It
// clears the last error, so requests wait for the new process instead of
// getting a stale failure.
func (s *supervisor) setStopped() {
	s.update(func() {
		s.running = false
		s.buildErr = ""
	})
}

// setError records a build or start failure. A running app keeps serving.
func (s *supervisor) setError(msg string) {
	s.update(func() { s.buildErr = msg })
}

func (s *supervisor) broadcast(ev devEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *supervisor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/_arc/dev/events" {
		s.serveEvents(w, r)
		return
	}
	if s.vite != nil && isViteRequest(r) {
		s.forward(w, r, s.vite)
		return
	}
	target, failure := s.waitForApp(r.Context())
	if target == nil {
		s.writeUnavailable(w, r, failure)
		return
	}
	s.forward(w, r, target)
}

// vitePrefix is the Vite base path under `arc dev` (see arcVite). Every Vite
// URL, including the entry module and the HMR websocket, starts with it.
const vitePrefix = "/_arc/vite/"

func isViteRequest(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, vitePrefix) ||
		strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), "vite-hmr")
}

// forward proxies r to target, including websocket upgrades and streamed responses.
func (s *supervisor) forward(w http.ResponseWriter, r *http.Request, target *url.URL) {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			// Keep the browser's Host so CSRF and redirect checks see the public origin.
			pr.Out.Host = pr.In.Host
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.writeUnavailable(w, r, "proxy error: "+err.Error())
		},
	}
	proxy.ServeHTTP(w, r)
}

// waitForApp returns the app URL, or nil and a reason when no app can serve the request.
func (s *supervisor) waitForApp(ctx context.Context) (*url.URL, string) {
	timeout := time.NewTimer(s.parkTimeout)
	defer timeout.Stop()
	for {
		s.mu.Lock()
		running, target, buildErr, changed := s.running, s.target, s.buildErr, s.changed
		s.mu.Unlock()
		if running {
			return target, ""
		}
		if buildErr != "" {
			return nil, buildErr
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, "request canceled"
		case <-timeout.C:
			return nil, fmt.Sprintf("the app did not start within %s", s.parkTimeout)
		}
	}
}

func (s *supervisor) serveEvents(w http.ResponseWriter, r *http.Request) {
	events := make(chan devEvent, eventBufferSize)
	s.mu.Lock()
	s.subscribers[events] = struct{}{}
	buildErr, generation := s.buildErr, s.generation
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subscribers, events)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	rc := http.NewResponseController(w)
	if _, err := io.WriteString(w, "retry: 1000\n\n"); err != nil {
		return
	}
	if err := writeEvent(w, devEvent{Type: "hello", Generation: generation}); err != nil {
		return
	}
	if buildErr != "" {
		if err := writeEvent(w, devEvent{Type: "error", Message: buildErr}); err != nil {
			return
		}
	}
	if err := rc.Flush(); err != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-events:
			if err := writeEvent(w, ev); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

func writeEvent(w io.Writer, ev devEvent) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err
}

// writeUnavailable answers a request that no app can serve. Soft navigations
// and actions get an NDJSON error frame that the dev overlay shows.
func (s *supervisor) writeUnavailable(w http.ResponseWriter, r *http.Request, msg string) {
	if strings.Contains(r.Header.Get("Accept"), "application/x-ndjson") {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"kind":  "error",
			"error": map[string]string{"message": "arc dev: app unavailable", "stack": msg},
		})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	s.mu.Lock()
	generation := s.generation
	s.mu.Unlock()
	_ = unavailableTmpl.Execute(w, struct{ Message, Generation string }{msg, generation})
}

var unavailableTmpl = template.Must(template.New("arc-dev-unavailable").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>arc dev: app unavailable</title>
  <style>body{margin:0;padding:2rem;background:#18181b;color:#f4f4f5;font:14px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace}h1{margin:0 0 1rem;color:#f87171;font-size:16px}pre{white-space:pre-wrap;padding:1rem;background:#09090b;border-radius:6px}</style>
</head>
<body>
  <h1>arc dev: app unavailable</h1>
  <pre>{{.Message}}</pre>
  <p>Fix the error and save. This page reloads when the app starts.</p>
  <script>var g={{.Generation}};new EventSource("/_arc/dev/events").onmessage=function(e){var m=JSON.parse(e.data);if(m.type==="reload"||(m.type==="hello"&&m.generation&&m.generation!==g))location.reload()};</script>
</body>
</html>
`))

// prefixWriter writes each complete line with a prefix. Writers that share mu
// do not interleave their lines.
type prefixWriter struct {
	mu      *sync.Mutex
	w       io.Writer
	prefix  string
	pending []byte
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending = append(p.pending, b...)
	for {
		i := bytes.IndexByte(p.pending, '\n')
		if i < 0 {
			return len(b), nil
		}
		if _, err := fmt.Fprintf(p.w, "%s%s\n", p.prefix, p.pending[:i]); err != nil {
			return 0, err
		}
		p.pending = p.pending[i+1:]
	}
}
