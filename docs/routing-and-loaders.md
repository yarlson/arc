# Routing and Loaders

`arc` registers routes explicitly on Go's standard `net/http.ServeMux`. Every route has a unique string ID that maps to a React component in `defineRoutes(...)`.

## Nested Layouts and Pages

Use `arc.Layout` for shared shells and `arc.Page` for leaf routes. Attach children with `arc.Parent(...)`:

```go
root := arc.Layout(app, "/", "root", loadRoot)
proj := arc.Layout(app, "/projects/{id}", "project", loadProject, arc.Parent(root))
arc.Page(app, "/projects/{id}/tasks", "tasks", loadTasks, arc.Parent(proj))
arc.Page(app, "/projects/{id}/settings", "settings", loadSettings, arc.Parent(proj))
```

When a request hits `/projects/42/tasks`:

1. Route middleware (`arc.Use`) runs sequentially from root to leaf before any loader starts.
2. Go runs `loadRoot`, `loadProject`, and `loadTasks` in parallel goroutines.
3. Each loader receives `(ctx context.Context, w *arc.Responder, r *http.Request)` (with `r.PathValue("id")` populated by `http.ServeMux`).
4. Loaders emit headers, cookies, and cache policies via their own `*arc.Responder` (`w.SetHeader`, `w.AddHeader`, `w.SetCookie`, `w.SetCacheControl`); `arc` merges them deterministically from root to leaf.
5. Explicit status errors (`arc.NotFound`, `arc.Forbidden`, `arc.Error`) preserve succeeded parent layouts and render inside route error boundaries. Unexpected errors and panics are logged and return HTTP 500 without leaking details in production; in [dev mode](dev-tools.md), the response carries the message and stack trace for the error overlay.

## Route Middleware

Attach standard `func(http.Handler) http.Handler` middleware with `arc.Use(...)` on any `arc.Layout` or `arc.Page`:

```go
protected := arc.Layout(app, "/admin", "admin", loadAdmin,
    arc.Parent(root),
    arc.Use(requireSession),
)
arc.Page(app, "/admin/users", "users", loadUsers, arc.Parent(protected))
```

Middleware on a layout applies to all descendant pages and runs sequentially (`root -> leaf`) before `runChain` starts, so unauthorized requests never execute child loaders. If middleware calls `http.Redirect` during soft navigation (`Accept: application/x-ndjson`), `arc` validates the relative path and sends an NDJSON `redirect` frame automatically.

## Response Headers, Cookies, and Caching

Because route loaders run in parallel, each loader receives its own `*arc.Responder` instead of a shared `http.ResponseWriter`:

```go
func loadPost(ctx context.Context, w *arc.Responder, r *http.Request) (PostData, error) {
    w.SetHeader("X-Region", "eu-central-1")
    w.AddHeader("X-Trace", "post")
    w.SetCookie(&http.Cookie{Name: "theme", Value: "dark", Path: "/"})
    w.SetCacheControl(arc.CacheControl{
        Public:               true,
        MaxAge:               30 * time.Second,
        StaleWhileRevalidate: 60 * time.Second,
    })
    return post, nil
}
```

You can also set a static route cache policy with `arc.Cache(arc.CacheControl{...})`. Across a route chain:

- Any `NoStore` wins for the whole response.
- Any `Private` or `Set-Cookie` downgrades the response to `private` and omits `s-maxage`.
- Numeric lifetimes (`MaxAge`, `SMaxAge`, `StaleWhileRevalidate`) take the minimum across routes.
- Whenever `Cache-Control` is emitted (and is not `no-store`), `arc` appends `Accept` and `X-Arc-Loaded` to `Vary` so caches never confuse HTML, NDJSON, or partial payloads.
- Framing headers (`Content-Type`, `Content-Length`, `Transfer-Encoding`) are protected from user writes, and `500` responses never emit loader cache headers.

## Status Errors, Error Boundaries, and 404 Catch-All

Return `arc.NotFound("post not found")`, `arc.Forbidden("members only")`, or `arc.Error(status, message)` from any loader. Succeeded parent layouts remain mounted while the failing route renders its error boundary with the real HTTP status code (`404`, `403`, etc.).

Register a custom React 404 page for unmatched `GET`/`HEAD` requests with `arc.NotFoundPage` (register the home page with `"/{$}"` so unmatched paths reach it):

```go
arc.Page(app, "/{$}", "home", loadHome, arc.Parent(root))
arc.NotFoundPage(app, "notFound", loadNotFound, arc.Parent(root))
```

On the client, opt into per-route error components inside `defineRoutes`, or set an app-wide `errorFallback` on `<ArcProvider>`:

```tsx
const routes = defineRoutes({
  root: RootLayout,
  post: { component: PostPage, error: PostError },
});

<ArcProvider routes={routes} errorFallback={AppError} />
```

Error boundaries catch both loader status errors and render/`Defer[T]` errors, bubble to the nearest ancestor route with an `error` component, and reset automatically on navigation.

## Dynamic `<head>` Metadata

Attach `arc.Meta` to any layout or page. Child metadata fields override parent fields:

```go
arc.Page(app, "/posts/{slug}", "post", loadPost,
    arc.Parent(root),
    arc.Meta(func(p PostData) arc.Head {
        return arc.Head{
            Title:       p.Title + " · Arc Blog",
            Description: p.Description,
            Canonical:   "https://example.com/posts/" + p.Slug,
            OGTitle:     p.Title,
        }
    }),
)
```

## Redirects

Return `arc.Redirect(path, status)` from any loader. `arc` validates that the target is a safe relative path (blocking external and protocol-relative open redirects):

- On initial HTML `GET`: sends a standard HTTP redirect (`302`/`303`).
- On soft navigation (`Accept: application/x-ndjson`): sends `{"kind":"redirect","location":"/login"}` and navigates cleanly on the client.

## Selective Soft Navigation and Prefetching

For every layout in a route chain, Go computes a deterministic instance key from its path wildcards (for example `project:id=42`) and includes `layoutKeys` in the initial payload. When the user clicks `<Link to="/projects/42/settings">`, the client sends:

- `Accept: application/x-ndjson`
- `X-Arc-Loaded: root,project:id=42`

Go skips every layout whose key matches (`root` and `project`), runs only `settings`, and streams NDJSON. Navigating to `/projects/99/tasks` sends `project:id=42`, which does not match `id=99`, so Go automatically reloads `project`.

Enable link prefetching with `<Link prefetch="intent" | "render">` (default `"none"`) or the `usePrefetch()` hook:

- `prefetch="intent"` prefetches on hover or focus after a short debounce (60 ms).
- `prefetch="render"` prefetches via `IntersectionObserver` when the link enters the viewport (skipped when `navigator.connection.saveData` is enabled).
- Prefetch requests send `X-Arc-Prefetch: 1`, deduplicate in-flight streams when clicked, respect a bounded LRU cache (16 entries, 30 s TTL), and clear automatically on actions, `revalidate()`, and `arc dev` reloads.

## Reading Route Data on the Client

```tsx
const data = useLoaderData();                // data of the route that renders this component
const root = useLoaderData("root");          // data of any route in the active chain
const params = useParams();                  // { id: "42" } for /projects/{id}/tasks
const { navigating, pendingUrl, error, navigate, revalidate } = useNavigation();
const prefetch = usePrefetch();
```

- `useLoaderData(routeID)` and `useParams(routeID)` throw if `routeID` is not in the active chain.
- `pendingUrl` holds the target URL while a soft navigation is in flight, so navbars can highlight the destination link immediately.
- `revalidate()` reloads every loader for the current URL, including layouts, and keeps component state.
- `error` is set when a soft navigation or revalidation fails, for example with HTTP 404 or 500, and is cleared by the next successful one.
- A route ID that Go returns but `defineRoutes` does not contain throws an error that names the route.
- Soft navigation updates `<title>`, `<meta name="description">`, `<link rel="canonical">`, and the `og:title` and `og:image` tags from `arc.Meta`. Fields from layouts that the navigation did not reload stay in effect.
