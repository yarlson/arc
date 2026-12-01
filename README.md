# arc

`arc` is a Go-first fullstack framework for React 19 frontends and pure-Go backends.

It brings the Remix and TanStack Start model to Go: nested route loaders, streaming deferred data, typed actions, and end-to-end TypeScript types. Your app compiles into one static `CGO_ENABLED=0` Go binary. Production needs no Node.js, Bun, V8, or embedded JavaScript engine.

## Features

- **Stdlib-first Go 1.27 backend:** Built on the Go standard library (`net/http.ServeMux`, `http.CrossOriginProtection`, `http.ResponseController`, and `reflect`) with `CGO_ENABLED=0`. External Go dependencies are added only where they remove real complexity.
- **No initial fetch waterfall:** On `GET`, Go runs matched route loaders in parallel and renders dynamic `<head>` SEO and OpenGraph tags. It embeds `window.__ARC_INIT__` in the HTML and streams `<script>__ARC_PUSH__(...)</script>` chunks as `arc.Defer[T]` goroutines finish.
- **Nested layouts and soft navigation:** React 19 renders the entire UI through `<ArcProvider>`, `<Outlet>`, `<Link>`, and `<Form>`. Route transitions send `X-Arc-Loaded` so Go skips unchanged root loaders while React keeps mounted layout state intact.
- **Typed actions with CSRF protection:** `POST /_arc/action/{name}` runs behind `http.CrossOriginProtection` and `http.MaxBytesReader`. `arc.ActionError` returns HTTP 422 for user-facing errors, while unexpected errors return HTTP 500. Successful actions revalidate active loaders in the same NDJSON response, or return `303 See Other` when JavaScript is disabled.
- **Zero-AST TypeScript codegen and Vite plugin:** `app.WriteTypesFile` uses `reflect.TypeFor` (<1 ms) to generate `ArcRoutes` and `ArcActions`, mapping `arc.Defer[T]` to `Promise<T>`. `@yarlson/arc/vite` regenerates types automatically when `.go` files change during `vite dev`.
- **One-command dev server:** `arc new` scaffolds a project. `arc dev` serves Go and Vite on one port, rebuilds Go on save, holds requests while the server restarts, and reloads loader data without losing React state. In dev mode, an error overlay shows Go build errors and loader panics with stack traces, and a dev tools panel shows routes, loader timings, `Defer[T]` arrival, actions, and `<head>` tags.

## Request Lifecycle

```text
Initial GET /projects/42/tasks
  Browser ──▶ Go (ServeMux)
                 ├── runs root, project, and tasks loaders in parallel
                 ├── flushes HTML <head> (SEO/OG) + window.__ARC_INIT__ (no fetch waterfall)
                 └── streams <script>__ARC_PUSH__(...)</script> as Defer[T] goroutines finish

Soft Nav <Link to="/projects/42/settings">
  Browser ──▶ Go (Accept: application/x-ndjson, X-Arc-Loaded: root)
                 └── skips root, runs changed loaders, streams NDJSON -> React updates <Outlet />

Action <Form action="tasks.create">
  Browser ──▶ Go (POST /_arc/action/tasks.create, CrossOriginProtection)
                 └── runs mutation + revalidates X-Arc-Route loaders in one NDJSON response
```

## Quick Start

Install the Go module and React 19 client:

```bash
go get github.com/yarlson/arc@v0.2.0
npm install @yarlson/arc@^0.2.0 react@^19 react-dom@^19
```

Or create a new project and start the dev server:

```bash
go run github.com/yarlson/arc/cmd/arc@v0.2.0 new hello
cd hello
go get github.com/yarlson/arc@v0.2.0
go get -tool github.com/yarlson/arc/cmd/arc
(cd web && npm install)
go tool arc dev   # open http://localhost:8080
```

### Go backend (`main.go`)

```go
app := arc.New(arc.WithAssets(distFS))

root := arc.Layout(app, "/", "root", loadRoot)
arc.Page(app, "/projects/{id}/tasks", "tasks", loadTasks,
    arc.Parent(root),
    arc.Meta(func(d TasksData) arc.Head {
        return arc.Head{Title: "Tasks · Arc"}
    }),
)

arc.Action(app, "tasks.create", createTask)
log.Fatal(app.Run(":8080")) // -addr, -dev, and -typegen for arc dev
```

### Vite config (`web/vite.config.ts`)

```ts
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { arcVite } from "@yarlson/arc/vite";

export default defineConfig({
  plugins: [
    react(),
    arcVite({ goDir: "..", typegenOut: "src/arc.gen.ts", entry: "src/main.tsx" }),
  ],
});
```

### React 19 frontend (`web/src/main.tsx`)

```tsx
import { Suspense, use } from "react";
import { createRoot } from "react-dom/client";
import { ArcProvider, Form, Outlet, createTypedHooks, defineRoutes } from "@yarlson/arc";
import type { ArcActions, ArcParams, ArcPath, ArcRoutes } from "./arc.gen";

const { useLoaderData } = createTypedHooks<ArcRoutes, ArcActions, ArcParams, ArcPath>();

function TasksPage() {
  const data = useLoaderData("tasks");
  return (
    <main>
      <Suspense fallback={<p>Loading stats...</p>}>
        <StatsView promise={data.stats} />
      </Suspense>
      <Form action="tasks.create">
        <input name="title" required />
        <button type="submit">Add</button>
      </Form>
    </main>
  );
}
```

## Examples

| Example | Path | Demonstrates |
| :--- | :--- | :--- |
| **Tasks** | [`examples/tasks`](examples/tasks) | Three-level nested layouts (`root` → `project` → `tasks`/`settings`), `Defer[Stats]`, `tasks.create` action, `arcVite`, single-binary build |
| **Blog** | [`examples/blog`](examples/blog) | Dynamic SEO and OpenGraph `<head>` tags, streaming `Defer[[]Comment]`, loader redirects, `arc.ActionError` 422 validation |

## Documentation

Read the guides in [`docs/`](docs/) or browse the web docs at [yarlson.github.io/arc](https://yarlson.github.io/arc/) (run locally with `make dev-docs`):

- [Getting Started](docs/getting-started.md)
- [Routing and Loaders](docs/routing-and-loaders.md)
- [Streaming with `Defer[T]`](docs/streaming-defer.md)
- [Actions and CSRF Protection](docs/actions-and-csrf.md)
- [Typegen and Vite Integration](docs/typegen-and-vite.md)
- [Dev Server and Dev Tools](docs/dev-tools.md)
- [Deployment](docs/deployment.md)

## Agentic Experience (AX)

Install the `arc` agent skill for Claude Code, Codex, Cursor, Antigravity, and other compatible agents:

```bash
npx skills add yarlson/arc
```

Agents can also read the published documentation directly:

- **Full single-file docs:** [`https://yarlson.github.io/arc/llms-full.txt`](https://yarlson.github.io/arc/llms-full.txt)
- **LLM index:** [`https://yarlson.github.io/arc/llms.txt`](https://yarlson.github.io/arc/llms.txt)
- **Raw markdown guides:** `https://yarlson.github.io/arc/docs/<guide>.md`
- **Agent Skill:** [`skills/arc/SKILL.md`](skills/arc/SKILL.md) (also at [`https://yarlson.github.io/arc/SKILL.md`](https://yarlson.github.io/arc/SKILL.md))
- **Repo agent instructions:** [`AGENTS.md`](AGENTS.md)

## Makefile Commands

```bash
make help            # List all targets
make check           # Run all tests, typechecks, example builds, and web docs build
make test            # Run Go (CGO_ENABLED=0, -race, vet) and client tests
make build-examples  # Build Vite bundles and static CGO_ENABLED=0 binaries in bin/
make dev-tasks       # Start arc dev (Go live reload + Vite HMR) for examples/tasks
make dev-blog        # Start arc dev (Go live reload + Vite HMR) for examples/blog
make dev-docs        # Start the web documentation site locally
```

## Tradeoff

Go runs no JavaScript on the server. Go renders `<head>` metadata on the server, and React mounts `<div id="root">` on the client with `createRoot`.

You give up pre-rendered React body HTML before JavaScript loads. In return, you deploy one static `CGO_ENABLED=0` Go binary, run no Node.js or Bun server in production, and avoid React hydration mismatches.
