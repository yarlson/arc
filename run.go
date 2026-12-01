package arc

import (
	"flag"
	"net/http"
	"os"
	"time"
)

// Run serves the app on addr, or does what the command line or environment asks:
//
//	-addr    or ARC_ADDR         listen address instead of addr
//	-dev     or ARC_DEV_ORIGIN   Vite dev server origin; turns on dev mode (see WithDevServer)
//	-typegen or ARC_TYPEGEN      write TypeScript types to this path and return
//
// Flags take precedence over environment variables. Run defines its flags on
// flag.CommandLine and parses it, so define your own flags before calling Run.
// If the program already parsed the command line, Run reads only the environment.
func (a *App) Run(addr string) error {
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
	a.logger.Info("arc: listening", "addr", addr, "dev", a.devMode())
	srv := &http.Server{Addr: addr, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}
