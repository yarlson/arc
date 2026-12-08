package arc

import (
	"context"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const defaultShutdownTimeout = 10 * time.Second

// WithShutdownTimeout sets the maximum time Run and RunContext wait for
// in-flight HTTP requests and arc.After tasks to drain after shutdown begins.
// The default is 10 seconds.
func WithShutdownTimeout(d time.Duration) Option {
	return func(a *App) {
		if d > 0 {
			a.shutdownTimeout = d
		}
	}
}

// Run serves the app on addr until SIGINT or SIGTERM, then gracefully drains
// active HTTP requests and arc.After background tasks. It reads settings from
// flags or environment variables:
//
//	-addr    or ARC_ADDR         listen address instead of addr
//	-dev     or ARC_DEV_ORIGIN   Vite dev server origin; turns on dev mode (see WithDevServer)
//	-typegen or ARC_TYPEGEN      write TypeScript types to this path and return
//
// Flags take precedence over environment variables. Run defines its flags on
// flag.CommandLine and parses it, so define your own flags before calling Run.
// If the program already parsed the command line, Run reads only the environment.
func (a *App) Run(addr string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		}
	}()
	return a.RunContext(ctx, addr)
}

// RunContext serves the app on addr until ctx is canceled, then gracefully
// drains active HTTP requests and arc.After tasks within the configured
// shutdown timeout (see WithShutdownTimeout). It honors the same flags and
// environment variables as Run.
func (a *App) RunContext(ctx context.Context, addr string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if env := os.Getenv("ARC_ADDR"); env != "" {
		addr = env
	}
	devOrigin := os.Getenv("ARC_DEV_ORIGIN")
	typegenPath := os.Getenv("ARC_TYPEGEN")
	if !flag.Parsed() {
		flag.StringVar(&addr, "addr", addr, "HTTP listen address")
		flag.StringVar(&devOrigin, "dev", devOrigin, "Vite dev server origin (e.g. http://localhost:5173); turns on dev mode")
		flag.StringVar(&typegenPath, "typegen", typegenPath, "write generated TypeScript types to this path and exit")
		flag.Parse()
	}

	if typegenPath != "" {
		return a.WriteTypesFile(typegenPath)
	}
	if devOrigin != "" {
		a.enableDevServer(devOrigin, "")
	}
	if ctx.Err() != nil {
		timeout := a.shutdownTimeout
		if timeout <= 0 {
			timeout = defaultShutdownTimeout
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return a.Wait(shutdownCtx)
	}

	handler := a.Handler()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	a.logger.Info("arc: listening", "addr", ln.Addr().String(), "dev", a.devMode())
	connCtx, cancelConns := context.WithCancel(context.Background())
	defer cancelConns()
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return connCtx
		},
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		timeout := a.shutdownTimeout
		if timeout <= 0 {
			timeout = defaultShutdownTimeout
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		shutdownErr := srv.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			cancelConns()
			a.after.cancelAll()
			_ = srv.Close()
		}
		<-serveErr
		waitErr := a.Wait(shutdownCtx)
		if shutdownErr != nil && errors.Is(waitErr, shutdownCtx.Err()) {
			return shutdownErr
		}
		return errors.Join(shutdownErr, waitErr)
	}
}
