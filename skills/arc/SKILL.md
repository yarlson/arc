---
name: arc
description: Build fullstack Go + React 19 apps with github.com/yarlson/arc and @yarlson/arc. Use when creating or modifying arc routes, nested layouts, Defer[T] streaming loaders, typed CSRF-protected actions, automatic TypeScript typegen, Vite embedded asset builds, or the arc dev server and dev tools.
---

# arc

`arc` is a fullstack framework for building React 19 apps with a Go backend: nested route loaders, streaming `Defer[T]` queries, typed actions, end-to-end TypeScript types, and single-binary deployment (`//go:embed`, `CGO_ENABLED=0`).

## Install

```bash
go get github.com/yarlson/arc@v0.2.0
npm install @yarlson/arc@^0.2.0 react@^19 react-dom@^19
```

## Develop

```bash
go run github.com/yarlson/arc/cmd/arc@v0.2.0 new hello   # scaffold a project
go get -tool github.com/yarlson/arc/cmd/arc
go tool arc dev      # Go and Vite on one port (127.0.0.1:8080), rebuilds Go on save, keeps React state
go tool arc doctor   # check toolchain, frontend install, dist/, generated types, and defineRoutes keys
go tool arc build    # typegen, vite build, tsc, CGO_ENABLED=0 go build -o bin/<name>
```

`arc dev` requires `main.go` to accept `-addr`, `-dev`, and `-typegen`; `log.Fatal(app.Run(":8080"))` provides all three. In dev mode the browser shows an error overlay for Go build errors and loader, action, query, and `Defer[T]` failures, and an **arc** dev tools panel that `arcVite` loads only in `vite dev`. Production responses and bundles never include them.

## Go Backend Pattern

```go
//go:embed all:web/dist
var embeddedDist embed.FS

func newApp() *arc.App {
	var opts []arc.Option
	if sub, err := fs.Sub(embeddedDist, "web/dist"); err == nil {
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

func main() {
	// Run handles -addr, -dev (dev mode with Vite), and -typegen, as arc dev expects.
	if err := newApp().Run(":8080"); err != nil {
		log.Fatal(err)
	}
}
```

* **Streaming slow fields:** Put `arc.Defer[T]` on your loader struct and populate it with `arc.Async(ctx, func(ctx context.Context) (T, error) { ... })`. Typegen emits `Promise<T>`.
* **Headers, cookies, and caching:** Loaders have signature `func(ctx context.Context, w *arc.Responder, r *http.Request) (T, error)` and actions have `func(ctx context.Context, w *arc.Responder, r *http.Request, in In) (Out, error)`. Call `w.SetHeader`, `w.AddHeader`, `w.SetCookie`, `w.SetCacheControl` (or static `arc.Cache(...)`), and `w.ClearClientCache()`. Policies merge from root to leaf, `Set-Cookie` forces `private`, and `Vary: Accept, X-Arc-Loaded, X-Arc-Only` is added automatically. Action cookies propagate into same-round-trip revalidation.
* **Status errors & 404s:** Return `arc.NotFound("...")`, `arc.Unauthorized("...")`, `arc.Forbidden("...")`, or `arc.Error(status, msg)` from loaders to render route error boundaries while keeping parent layouts mounted. Register an unmatched-route catch-all with `arc.NotFoundPage(app, "notFound", ...)` (and register home as `"/{$}"`).
* **Middleware, CSRF, & CSP nonces:** Attach app-wide middleware with `arc.WithMiddleware(...)` (runs inside `CrossOriginProtection` on all requests), allow trusted cross-origin callers with `arc.WithTrustedOrigins(...)`, attach CSP nonces to every rendered `<script>` with `arc.WithCSPNonce(fn)`, and attach route/action middleware with `arc.Use(...)`, `arc.WithActionMiddleware(...)`, and `arc.ActionUse(...)`.
* **Rich `<head>` & `public/` files:** `arc.Head` supports `TitleTemplate`, `Robots`, `OGDescription`, `OGType`, `OGURL`, `TwitterCard`, `Lang`, `Dir`, `HTMLClass`, `Meta`, `Links`, and `JSONLD`. `arc.WithAssets` serves embedded Vite `public/` root files with `ETag` and `must-revalidate` whenever no explicit route matches.
* **Graceful shutdown & post-response tasks:** `app.Run` (on `SIGINT`/`SIGTERM`) and `app.RunContext` (on context cancellation) drain active HTTP requests and `arc.After(ctx, fn)` tasks within `arc.WithShutdownTimeout` (default `10s`); call `app.Wait(ctx)` in tests or custom servers.
* **Typed actions, queries, uploads & field errors:** Return `arc.ActionError("message")` or `arc.ActionFieldErrors("message", fields)` for `422` validation errors. Use `*multipart.FileHeader` / `[]*multipart.FileHeader` in action inputs for multipart uploads (`File | null` / `File[]` in typegen). Register cacheable read-only GET queries with `arc.Query[In, Out]` (`GET /_arc/query/{name}`, `arc.QueryCache`, `arc.QueryUse`, `arc.WithQueryMiddleware`, typed via `ArcQueries` and `useQuery`). Return normal Go errors for `500` internal failures (sanitized automatically).
* **Caching, scoped reloads & router ergonomics:** Call `w.ClearClientCache()` on login/logout to purge client SWR route caches (`<ArcProvider staleTime gcTime>`), prefetches, query caches, and snapshots. Use `useFetcher()` and `revalidate({ only })` / `{ revalidate: false | [...] }` for scoped reloads. Use structured `<Link route params search />`, `<NavLink>`, `useHref()`, `useSearchParams()`, `useNavigation()` (`pathname`/`search`/`hash`/`chain`/`delayedPending`), `<Link viewTransition>`, shallow routing (`{ shallow: true }`), `useSnapshot()`, `useBlocker()`, `<WhenVisible>`, and `usePoll()`.
* **Observability & testing:** Wire tracing/metrics via `arc.WithHooks(arc.Hooks{OnLoader, OnAction, OnQuery, OnDefer})` and unit-test loaders/NDJSON streams with `github.com/yarlson/arc/arctest`.
* **Redirects:** Return `arc.Redirect("/relative-path", http.StatusFound)` from loaders or `http.StatusSeeOther` from actions. External URLs are rejected.
* **Typegen flag:** `app.Run` supports `-typegen <path>`. Without `Run`, call `app.WriteTypesFile(path)` for that flag yourself.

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
import type { ArcActions, ArcParams, ArcPath, ArcQueries, ArcRoutes, Stats } from "./arc.gen";

const { useLoaderData, useAction, useQuery, useParams, useHref, Link, NavLink, Form } =
  createTypedHooks<ArcRoutes, ArcActions, ArcParams, ArcPath, ArcQueries>();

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
3. **Re-run `-typegen` after changing Go structs** (or let `arc dev` or `arcVite` run it on `.go` saves). Check it in CI with `go tool arc typegen -check`.
4. **Use `<Form action="name">` for HTML forms** (submits `application/x-www-form-urlencoded`, or `multipart/form-data` automatically when `encType="multipart/form-data"` or file inputs are present; read `{ pending, error, fieldErrors }` inside children with `useFormState()`), and `useAction("name")` for JSON or programmatic `FormData` calls. Use `usePendingActions()` and React 19 `useOptimistic` for optimistic UI.
5. **Read parent layout data with `useLoaderData("routeID")`** ; the route must be in the active chain. Every route ID that Go registers needs a component in `defineRoutes` (plain component or `{ component, error }` for route error boundaries). Use `<Link prefetch="intent" | "render">` or `usePrefetch()` for route prefetching, and `useNavigation().pendingUrl` for pending link states.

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
