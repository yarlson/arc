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

`arc.WithAssets` reads `.vite/manifest.json`, injects hashed `<script type="module">` and `<link rel="stylesheet">` tags into `<head>`, and serves existing files under `/assets/*` with `Cache-Control: public, max-age=31536000, immutable` (returning `404` without immutable headers for missing paths or directories).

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
}))
```

## Architecture Tradeoff

Because no JavaScript engine runs on the backend, `<head>` metadata is server-rendered by Go while `<div id="root">` mounts on the client via `createRoot`. You get a single static binary, zero Node/Bun runtime ops, and zero hydration mismatches, while giving up pre-rendered React body HTML before JavaScript loads.
