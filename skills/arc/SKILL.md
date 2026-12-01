---
name: arc
description: Build fullstack Go (CGO_ENABLED=0) + React 19 apps with github.com/yarlson/arc and @yarlson/arc. Use when creating or modifying arc routes, nested layouts, Defer[T] streaming loaders, typed CSRF-protected actions, reflect TypeScript typegen, Vite embedded asset builds, or the arc dev server and dev tools.
---

# arc

`arc` pairs a stdlib-first Go 1.27 (`CGO_ENABLED=0`) backend with a React 19 frontend compiled by Vite and embedded via `//go:embed`.

## Install

```bash
go get github.com/yarlson/arc@v0.1.0
npm install @yarlson/arc@^0.1.0 react@^19 react-dom@^19
```

## Develop

Not in v0.1.0: `arc new`, `arc dev`, `arc build`, `arc doctor`, `App.Run`, the error overlay, and the dev tools need the next release of `github.com/yarlson/arc` and `@yarlson/arc`. With v0.1.0, run `go run . -dev http://localhost:5173` and `vite` in two terminals.

```bash
go run github.com/yarlson/arc/cmd/arc@latest new hello   # scaffold a project
go get -tool github.com/yarlson/arc/cmd/arc
go tool arc dev      # Go and Vite on one port (127.0.0.1:8080), rebuilds Go on save, keeps React state
go tool arc doctor   # check toolchain, frontend install, dist/, generated types, and defineRoutes keys
go tool arc build    # typegen, vite build, tsc, CGO_ENABLED=0 go build -o bin/<name>
```

`arc dev` requires `main.go` to accept `-addr`, `-dev`, and `-typegen`; `log.Fatal(app.Run(":8080"))` provides all three. In dev mode the browser shows an error overlay for Go build errors and loader, action, and `Defer[T]` failures, and an **arc** dev tools panel that `arcVite` loads only in `vite dev`. Production responses and bundles never include them.

## Go Backend Pattern

```go
//go:embed all:web/dist
var embeddedDist embed.FS

func newApp(devOrigin string) *arc.App {
	var opts []arc.Option
	if devOrigin != "" {
		opts = append(opts, arc.WithDevServer(devOrigin, "src/main.tsx"))
	} else if sub, err := fs.Sub(embeddedDist, "web/dist"); err == nil {
		opts = append(opts, arc.WithAssets(sub))
	}
	app := arc.New(opts...)

	root := arc.Layout(app, "/", "root", loadRoot)
	arc.Page(app, "/projects/{id}/tasks", "tasks", loadTasks,
		arc.Parent(root),
		arc.Meta(func(d TasksData) arc.Head {
			return arc.Head{Title: "Tasks · Arc", Description: d.Summary}
		}),
	)
	arc.Action(app, "tasks.create", createTask)
	return app
}
```

* **Streaming slow fields:** Put `arc.Defer[T]` on your loader struct and populate it with `arc.Async(ctx, func(ctx context.Context) (T, error) { ... })`. Typegen emits `Promise<T>`.
* **Typed actions & errors:** Return `arc.ActionError("message")` for user-facing `422` validation errors. Return normal Go errors for `500` internal failures (sanitized automatically).
* **Redirects:** Return `arc.Redirect("/relative-path", http.StatusFound)` from loaders or `http.StatusSeeOther` from actions. External URLs are rejected.
* **Typegen flag:** Support `-typegen <path>` calling `app.WriteTypesFile(*typegenPath)` in `main.go`.

## Vite Config (`web/vite.config.ts`)

```ts
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { arcVite } from "@yarlson/arc/vite";

export default defineConfig({
  plugins: [
    react(),
    arcVite({
      goDir: "..",
      typegenOut: "src/arc.gen.ts",
      entry: "src/main.tsx",
    }),
  ],
});
```

## React 19 Frontend Pattern (`web/src/main.tsx`)

```tsx
import { Suspense, use } from "react";
import { createRoot } from "react-dom/client";
import { ArcProvider, Form, Link, Outlet, createTypedHooks, defineRoutes } from "@yarlson/arc";
import type { ArcActions, ArcRoutes, Stats } from "./arc.gen";

const { useLoaderData, useAction } = createTypedHooks<ArcRoutes, ArcActions>();

function StatsView({ promise }: { promise: Promise<Stats> }) {
  const stats = use(promise);
  return <p>{stats.completed} / {stats.total}</p>;
}

const routes = defineRoutes({
  root: RootLayout, // renders <Outlet />
  tasks: TasksPage, // uses useLoaderData("tasks") and <Suspense><StatsView /></Suspense>
});

createRoot(document.getElementById("root")!).render(<ArcProvider routes={routes} />);
```

## Common Traps to Avoid

1. **No JS on the backend:** Never add a Node/Bun sidecar or embedded JS engine (`goja`, V8) for `arc` apps. Go renders dynamic `<head>` SEO/OpenGraph tags; React mounts `#root` via `createRoot` from inline `window.__ARC_INIT__`.
2. **Always commit `web/dist/.gitkeep`** (unignored in `.gitignore`) so `//go:embed all:web/dist` compiles before `vite build` runs.
3. **Re-run `-typegen` after changing Go structs** (or let `arc dev` or `arcVite` run it on `.go` saves). After the next release, check it in CI with `go tool arc typegen -check`.
4. **Use `<Form action="name">` for HTML forms** (submits `application/x-www-form-urlencoded` so checkboxes/numbers coerce identically with or without JS) and `useAction("name")` for JSON RPC calls.
5. **Read parent layout data with `useLoaderData("routeID")`** (next release; in v0.1.0 the argument is ignored and the hook returns the calling route's data); the route must be in the active chain. Every route ID that Go registers needs a component in `defineRoutes`.

## Verification

```bash
go run . -typegen web/src/arc.gen.ts
cd web && bun run typecheck && bun run build
cd ..
CGO_ENABLED=0 go test -race ./...
CGO_ENABLED=0 go build .
```

## Reference

When a task needs details beyond this skill (and network access is available), fetch `https://yarlson.github.io/arc/llms-full.txt` (~11 KB) for the complete docs in one request, or `https://yarlson.github.io/arc/llms.txt` to select a single guide.
