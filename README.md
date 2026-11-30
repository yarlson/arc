# arc

`arc` is a Go-first fullstack framework for React 19 frontends and pure-Go backends.

## Design

- **Pure Go backend (`CGO_ENABLED=0`)**: Uses only the Go 1.27 standard library (`net/http`, `http.CrossOriginProtection`, `http.ResponseController`, `reflect`). No Node.js, Bun, V8, or embedded JavaScript engine runs in production.
- **Zero-waterfall initial load**: On `GET`, Go runs matched nested route loaders in parallel, renders dynamic `<head>` SEO/OpenGraph metadata, embeds `window.__ARC_INIT__`, and streams `<script>__ARC_PUSH__(...)</script>` chunks as `arc.Defer[T]` goroutines finish.
- **Nested routes & selective soft navigation**: React renders 100% of the UI (`<ArcProvider>`, `<Outlet>`, `<Link>`, `<Form>`). Navigating to a sibling route skips unchanged parent loaders via `X-Arc-Loaded` and preserves mounted layout state.
- **Single-round-trip typed actions**: `POST /_arc/action/{name}` validates CSRF via `http.CrossOriginProtection`, runs the Go mutation, and streams revalidated loaders in the same NDJSON response (or responds `303 See Other` when JavaScript is disabled).
- **Zero-AST TypeScript codegen**: `app.WriteTypesFile(...)` inspects registered Go route and action types via `reflect.TypeFor`, mapping `arc.Defer[T]` to `Promise<T>`.

## Quick Start

```bash
# Generate TypeScript route and action types from Go
go run ./examples/tasks -typegen examples/tasks/web/src/arc.gen.ts

# Build the React 19 frontend into examples/tasks/web/dist
cd examples/tasks/web && bun install && bun run build

# Compile and run a single static Go binary (no CGO, no Node/Bun)
cd ../../..
CGO_ENABLED=0 go build -o tasks ./examples/tasks
./tasks
```

## Verification

```bash
CGO_ENABLED=0 go test ./...
go test -race ./...
cd client && bun run typecheck && bun test
```
