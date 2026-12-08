# Deployment

`arc` compiles your Go backend and Vite frontend into a single binary. Production needs no Node.js or Bun runtime.

## Embedding Production Assets

Embed Vite's `dist/` directory with `//go:embed`:

```go
//go:embed all:web/dist
var embeddedDist embed.FS

sub, _ := fs.Sub(embeddedDist, "web/dist")
app := arc.New(arc.WithAssets(sub))
```

`arc.WithAssets` reads `.vite/manifest.json`, injects hashed `<script type="module">` and `<link rel="stylesheet">` tags into `<head>`, serves existing files under `/assets/*` with `Cache-Control: public, max-age=31536000, immutable` (returning `404` without immutable headers for missing paths or directories), and serves non-internal root files copied from Vite's `public/` directory (such as `/favicon.ico`, `/robots.txt`, and `/images/og.png`) with a precomputed `ETag` and `Cache-Control: public, max-age=0, must-revalidate` (`304` on matching `If-None-Match`). Explicit `arc.Page` and `app.Handle` routes always take precedence over embedded `public/` files, and internal files (`.vite/`, `manifest.json`, `index.html`, dotfiles, and directories) are never exposed.

## Cross-Compiling with `CGO_ENABLED=0`

```bash
# 1. Build frontend assets
cd examples/tasks/web && bun run build

# 2. Build static Linux binary from macOS or CI
cd ../../..
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o tasks ./examples/tasks
```

## Minimal Scratch Container

```dockerfile
FROM scratch
COPY tasks /tasks
EXPOSE 8080
ENTRYPOINT ["/tasks", "-addr", ":8080"]
```

## Graceful Shutdown and Post-Response Tasks

`app.Run(addr)` listens for `SIGINT` and `SIGTERM` and delegates to `app.RunContext(ctx, addr)`. When the shutdown context is canceled, `arc` stops accepting new connections, drains in-flight HTTP requests (`ReadHeaderTimeout: 10s`, `IdleTimeout: 120s`), and then waits for background tasks scheduled with `arc.After` within `arc.WithShutdownTimeout(d)` (default `10s`).

Use `arc.After(ctx, fn)` from any loader, action, or middleware to run post-response work (audit logs, webhooks, email) after the HTTP handler returns without delaying the client response:

```go
arc.Action(app, "users.invite", func(ctx context.Context, w *arc.Responder, r *http.Request, in InviteInput) (InviteOutput, error) {
    invite, err := db.CreateInvite(ctx, in.Email)
    if err != nil {
        return InviteOutput{}, err
    }
    arc.After(ctx, func(bg context.Context) {
        _ = mailer.SendInvite(bg, invite)
    })
    return InviteOutput{ID: invite.ID}, nil
})
```

The `bg` context preserves request context values (such as trace spans) while staying detached from client disconnects, and panics are recovered and logged. In custom server harnesses or tests, call `app.Wait(ctx)` to drain active `arc.After` tasks.

## Observability Hooks

Wire OpenTelemetry spans, Prometheus metrics, or error trackers with zero extra dependencies using `arc.WithHooks`:

```go
app := arc.New(arc.WithHooks(arc.Hooks{
    OnLoader: func(ctx context.Context, e arc.LoaderEvent) (context.Context, func(error)) {
        ctx, span := tracer.Start(ctx, "loader:"+e.RouteID)
        return ctx, func(err error) { span.End() }
    },
    OnDefer: func(ctx context.Context, e arc.DeferEvent) (context.Context, func(error)) {
        // ctx inherits values from OnLoader, so deferred spans parent automatically.
        ctx, span := tracer.Start(ctx, "defer:"+e.RouteID)
        return ctx, func(err error) { span.End() }
    },
    OnAction: func(ctx context.Context, e arc.ActionEvent) (context.Context, func(error)) {
        ctx, span := tracer.Start(ctx, "action:"+e.Name)
        return ctx, func(err error) { span.End() }
    },
    OnQuery: func(ctx context.Context, e arc.QueryEvent) (context.Context, func(error)) {
        ctx, span := tracer.Start(ctx, "query:"+e.Name)
        return ctx, func(err error) { span.End() }
    },
}))
```

## Architecture Tradeoff

Because no JavaScript engine runs on the backend, `<head>` metadata is server-rendered by Go while `<div id="root">` mounts on the client via `createRoot`. You get a single static binary, zero Node/Bun runtime ops, and zero hydration mismatches, while giving up pre-rendered React body HTML before JavaScript loads.
