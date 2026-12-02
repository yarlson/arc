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

## Architecture Tradeoff

Because no JavaScript engine runs on the backend, `<head>` metadata is server-rendered by Go while `<div id="root">` mounts on the client via `createRoot`. You get a single static binary, zero Node/Bun runtime ops, and zero hydration mismatches, while giving up pre-rendered React body HTML before JavaScript loads.
