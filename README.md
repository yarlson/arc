# arc

`arc` is a Go-first fullstack framework for **React 19 frontends** and **pure-Go backends**.

It gives you the Remix / TanStack Start programming model—nested route loaders, streaming deferred data, single-round-trip typed actions, and end-to-end TypeScript types—compiled into **one static `CGO_ENABLED=0` Go binary** with zero Node.js, Bun, V8, or embedded JavaScript engine in production.

---

## Features

- **Pure Go 1.27 stdlib backend:** Zero external Go dependencies and `CGO_ENABLED=0`. Built directly on `net/http.ServeMux`, `http.CrossOriginProtection`, `http.ResponseController`, and `reflect`.
- **Zero-waterfall initial load:** On `GET`, Go executes matched nested route loaders in parallel, renders dynamic `<head>` SEO/OpenGraph metadata, embeds `window.__ARC_INIT__`, and streams `<script>__ARC_PUSH__(...)</script>` chunks over the open HTTP connection as `arc.Defer[T]` goroutines finish.
- **Nested layouts & selective soft navigation:** React 19 owns 100% of the UI (`<ArcProvider>`, `<Outlet>`, `<Link>`, `<Form>`). Navigating between routes skips unchanged root loaders via `X-Arc-Loaded` and preserves mounted layout state.
- **Typed actions with CSRF protection:** `POST /_arc/action/{name}` enforces `http.CrossOriginProtection` and `http.MaxBytesReader`, separates user-facing `arc.ActionError` (422) from internal errors (500), revalidates active loaders in one NDJSON round-trip, and falls back to `303 See Other` when JavaScript is disabled.
- **Zero-AST TypeScript codegen + Vite plugin:** `app.WriteTypesFile` uses `reflect.TypeFor` (<1 ms) to generate `ArcRoutes` and `ArcActions` (mapping `arc.Defer[T]` to `Promise<T>`). `@yarlson/arc/vite` keeps types synced automatically on `.go` saves during `vite dev`.

---

## Request Lifecycle

```text
Initial GET /projects/42/tasks
  Browser ──▶ Go (ServeMux)
                 ├── runs root, project, tasks loaders in parallel
                 ├── flushes HTML <head> (SEO/OG) + window.__ARC_INIT__ (zero fetch waterfall)
                 └── streams <script>__ARC_PUSH__(...)</script> as Defer[T] goroutines finish

Soft Nav <Link to="/projects/42/settings">
  Browser ──▶ Go (Accept: application/x-ndjson, X-Arc-Loaded: root)
                 └── skips root, runs changed loaders, streams NDJSON -> React updates <Outlet />

Action <Form action="tasks.create">
  Browser ──▶ Go (POST /_arc/action/tasks.create, CrossOriginProtection)
                 └── runs mutation + revalidates X-Arc-Route loaders in ONE NDJSON response
```

---

## Quick Start

```bash
go get github.com/yarlson/arc@v0.1.0
npm install @yarlson/arc@^0.1.0 react@^19 react-dom@^19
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
http.ListenAndServe(":8080", app.Handler())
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
import type { ArcActions, ArcRoutes } from "./arc.gen";

const { useLoaderData } = createTypedHooks<ArcRoutes, ArcActions>();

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

---

## Examples

| Example | Path | Demonstrates |
| :--- | :--- | :--- |
| **Tasks** | [`examples/tasks`](examples/tasks) | Nested 3-level layouts (`root` → `project` → `tasks`/`settings`), `Defer[Stats]`, `tasks.create` action, `arcVite`, single-binary build |
| **Blog** | [`examples/blog`](examples/blog) | Dynamic SEO & OpenGraph `<head>` tags, streaming `Defer[[]Comment]`, loader redirects, `arc.ActionError` 422 validation |

---

## Documentation

Markdown guides live in [`docs/`](docs/):

- [Getting Started](docs/getting-started.md)
- [Routing and Loaders](docs/routing-and-loaders.md)
- [Streaming with `Defer[T]`](docs/streaming-defer.md)
- [Actions and CSRF Protection](docs/actions-and-csrf.md)
- [Typegen and Vite Integration](docs/typegen-and-vite.md)
- [Deployment](docs/deployment.md)

Interactive web docs live in [`docs/web/`](docs/web/) (published at [yarlson.github.io/arc](https://yarlson.github.io/arc/), or run locally with `make dev-docs`).

---

## Agentic Experience (AX)

Install the `arc` agent skill (works with Claude Code, Codex, Cursor, Antigravity, and other compatible agents):

```bash
npx skills add yarlson/arc
```

Direct LLM documentation endpoints on GitHub Pages:

- **Full single-file docs:** [`https://yarlson.github.io/arc/llms-full.txt`](https://yarlson.github.io/arc/llms-full.txt)
- **LLM index:** [`https://yarlson.github.io/arc/llms.txt`](https://yarlson.github.io/arc/llms.txt)
- **Raw markdown guides:** `https://yarlson.github.io/arc/docs/<guide>.md`
- **Agent Skill:** [`skills/arc/SKILL.md`](skills/arc/SKILL.md) (also served at [`https://yarlson.github.io/arc/SKILL.md`](https://yarlson.github.io/arc/SKILL.md))
- **Repo agent instructions:** [`AGENTS.md`](AGENTS.md)

---

## Makefile Commands

```bash
make help            # List all targets
make check           # Run all tests, typechecks, example builds, and web docs build
make test            # Run Go (CGO_ENABLED=0, -race, vet) and client tests
make build-examples  # Build Vite bundles and static CGO_ENABLED=0 binaries in bin/
make dev-tasks       # Start Go + Vite HMR for examples/tasks
make dev-blog        # Start Go + Vite HMR for examples/blog
make dev-docs        # Start the web documentation site locally
```

---

## Tradeoff

Because Go executes zero JavaScript on the server, `<head>` metadata is server-rendered in Go while `<div id="root">` mounts on the client via `createRoot`. You trade away pre-rendered React body HTML before JavaScript loads in exchange for one static `CGO_ENABLED=0` Go binary, zero Node/Bun server operations, and zero React hydration mismatches.
