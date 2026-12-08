# Dev Server and Dev Tools

`arc dev` serves your Go app and Vite on one port. It rebuilds Go when you save a `.go` file and reloads loader data in the browser without losing React state. In dev mode, the browser also gets an error overlay and an inspector for routes, requests, actions, and `<head>` metadata.

## Start a project

```bash
go run github.com/yarlson/arc/cmd/arc@v0.2.0 new hello
cd hello
go get github.com/yarlson/arc@v0.2.0
go get -tool github.com/yarlson/arc/cmd/arc
(cd web && npm install)
go tool arc dev
```

`arc new <dir>` writes `main.go`, `go.mod`, `.gitignore`, and a `web/` frontend with Vite, React 19, a typed page, and an action. It refuses a directory that is not empty. The Go module path defaults to the directory name; if that name is not a valid module path, for example because it contains a space, `arc new` stops and asks for `-module`.

## Run the app: `App.Run` and `App.RunContext`

`app.Run(addr)` serves the app until `SIGINT` or `SIGTERM` (draining active requests and `arc.After` tasks within `arc.WithShutdownTimeout`, default `10s`) and reads its settings from flags or environment variables. Use `app.RunContext(ctx, addr)` when your process manages its own lifecycle context. Flags win.

| Flag | Environment | Meaning |
| :--- | :--- | :--- |
| `-addr` | `ARC_ADDR` | listen address instead of `addr` |
| `-dev` | `ARC_DEV_ORIGIN` | Vite origin, or a base path on the page's own origin such as `/_arc/vite`; turns on dev mode, like `arc.WithDevServer` |
| `-typegen` | `ARC_TYPEGEN` | write TypeScript types to the path and return |

```go
func main() {
    if err := newApp().Run(":8080"); err != nil {
        log.Fatal(err)
    }
}
```

`Run` defines its flags on `flag.CommandLine` and parses it, so define your own flags before you call it. If your program already parsed the command line, `Run` reads only the environment. An app that handles the three flags itself also works with `arc dev`.

## `arc dev`

`arc dev` then does this:

1. Starts Vite from `web/node_modules/.bin/vite` on the loopback port `-vite-port` (default `5173`).
2. Builds your app, runs `-typegen`, and writes `web/src/arc.gen.ts` only when its content changes.
3. Starts the app on a free loopback port with `-dev /_arc/vite`, and serves it on `-addr` (default `127.0.0.1:8080`). Open that address in the browser.
4. Polls the module for changed `.go`, `go.mod`, and `go.sum` files (tests excluded), then rebuilds and restarts.

Under `arc dev`, `arcVite` sets Vite's base to `/_arc/vite/`. The proxy on `-addr` sends every request under `/_arc/vite/`, and the HMR websocket, to Vite, and all other requests to the app. Module URLs are relative to the page's origin, so a page opened from another device works when `-addr` binds a LAN interface, and an entry module outside `src/` works too. In production, `arc.WithAssets` serves embedded files from Vite's `public/` directory (excluding internal files such as `manifest.json` and `index.html`) when no explicit route matches; under `arc dev`, Vite's `public/` files are not proxied automatically.

While the app restarts, the proxy holds incoming requests and sends them on when the new process listens, so the browser never sees a refused connection. After each restart, the browser reloads every loader for the current URL. Component state, such as open drawers, scroll position, and typed form input, stays in place.

If the build fails, the old process keeps serving and the error overlay shows the compiler output. If no process can serve a request, the proxy returns HTTP 503 with the error.

| Flag | Default | Meaning |
| :--- | :--- | :--- |
| `-pkg` | `.` | Go main package |
| `-web` | `web` | frontend directory |
| `-typegen-out` | `<web>/src/arc.gen.ts` | generated types file |
| `-addr` | `127.0.0.1:8080` | address the browser connects to. Dev mode sends error details and the route manifest to any client, so bind other interfaces only on a trusted network. |
| `-vite-port` | `5173` | loopback port of the Vite dev server; the browser reaches Vite through `-addr` |

Do not set `GOOS` for `go tool arc build`: `go tool` would build the arc command itself for that target. Use `-goos` and `-goarch`.

`arc dev` and `arc build` run typegen themselves and set `ARC_SKIP_TYPEGEN=1`, so the `arcVite` plugin does not run it again.

## Other commands

```bash
go tool arc typegen          # regenerate arc.gen.ts
go tool arc typegen -check   # exit 1 if arc.gen.ts is out of date (for CI)
go tool arc build            # typegen, vite build, tsc --noEmit, CGO_ENABLED=0 go build -o bin/<name>
go tool arc build -goos linux -goarch amd64   # typegen runs on this machine; only the final binary targets Linux
go tool arc doctor           # check Go version, frontend install, dist/, generated types, and defineRoutes
```

All commands accept `-pkg`, `-web`, and `-typegen-out`.

`arc doctor` warns when the keys of `defineRoutes({ ... })` in `web/src` differ from the Go route IDs. A route that always redirects needs no component, so this is a warning, not a failure.

## Dev mode

`arc.WithDevServer(origin, entry)` or `Run` with `-dev` turns on dev mode. Production servers never set it. In dev mode, `arc`:

- Installs the React Refresh preamble for `@vitejs/plugin-react`, so Fast Refresh works on pages that Go renders.
- Sends the real message, route ID, registration `file:line`, panic location, stack trace, and the five source lines around the failing line for loader, `Defer[T]`, action, and query failures. In production, clients get only `loader error`, `deferred load failed`, `action failed`, or `query failed`.
- Adds loader timings to every route payload.
- Serves the route, action, and query manifest at `GET /_arc/dev/manifest`, with a JSON example of each action and query input. Production returns 404.
- Logs one line per page request with loader timings.

## Server logs

Every app, in dev and production, logs loader errors and panics, `Defer[T]` failures, action failures, and query failures with the request path (without the query string), the route, action, or query name, the registration `file:line` of the route, action, query, or `arc.Async` call, and for panics the panic location and stack trace. The default logger is `slog.Default()`. Pass your own with `arc.WithLogger(logger)`.

An action that panics now returns HTTP 500 like an action that returns an error, instead of closing the connection.

## Dev tools and error overlay

The dev tools live in `@yarlson/arc/devtools`. In `vite dev`, the `arcVite` plugin adds `import "@yarlson/arc/devtools"` to your entry module. `vite build` never adds it, so production bundles contain no dev tools code. Turn this off with `arcVite({ devtools: false })`; loader data still reloads after each `arc dev` rebuild, because `ArcProvider` handles that itself. Without the plugin, add the import yourself:

```ts
if (import.meta.env.DEV) import("@yarlson/arc/devtools");
```

The dev tools are active only while the Go server runs in dev mode.

### Error overlay

`ArcProvider` shows an overlay for:

- Go build errors from `arc dev`
- unexpected 5xx loader, action, query, and `Defer[T]` failures, with the panic location, the source lines around it, the stack trace, and editor links (explicit 4xx `arc.NotFound`/`arc.Unauthorized`/`arc.Forbidden`/`arc.Error` responses render inside your route error boundary instead of opening the crash overlay)
- render errors in your route components, including a route ID that is missing from `defineRoutes`

Press `Esc` or click outside to close it. The next successful navigation or rebuild clears it.

In standalone `vite dev` without `arc dev`, a failed typegen run appears in Vite's own error overlay.

### Panel

An **arc** button appears in the bottom-left corner. It opens a panel with four tabs:

| Tab | Shows |
| :--- | :--- |
| routes | the route tree from Go with the active chain, each route's Go type, loader time, path params, and loader data, plus a button that reloads all loaders |
| network | each page load, soft navigation, prefetch, revalidation, action, and query, with loader times and when each `Defer[T]` value arrived. Controls delay every `Defer[T]` value (+500 ms, +2 s, +5 s) or reject it, so you can see your `<Suspense>` fallbacks and error boundaries. |
| actions | a log of action calls with input and output, and a form that sends JSON to any registered action, prefilled with the input type's zero value |
| head | the resolved title (with `TitleTemplate`), SEO, Open Graph, Twitter, `<html>` attributes, custom tags, a share-card preview, and warnings such as a relative `ogImage` |

Source locations open in your editor through Vite's `/__open-in-editor` endpoint. The panel renders in a Shadow DOM, so your CSS does not affect it.

## Testing Loaders and NDJSON Streams (`arctest`)

Use the stdlib-only `github.com/yarlson/arc/arctest` package to unit-test loaders that call `arc.Async` or mutate `w *arc.Responder` (`w.SetCookie`, `w.SetHeader`, `w.SetCacheControl`), and to assert on NDJSON responses from `httptest.ResponseRecorder`:

```go
req := httptest.NewRequest("GET", "/projects/42/tasks", nil)
req.SetPathValue("id", "42")
res := arctest.RunLoader(t, loadTasks, req)

stream := arctest.DecodeNDJSON(t, rec.Body)
```
