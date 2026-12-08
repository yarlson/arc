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
5. Explicit status errors (`arc.NotFound`, `arc.Unauthorized`, `arc.Forbidden`, `arc.Error`) preserve succeeded parent layouts and render inside route error boundaries. Unexpected errors and panics are logged and return HTTP 500 without leaking details in production; in [dev mode](dev-tools.md), the response carries the message and stack trace for the error overlay.

## App and Route Middleware

Attach app-wide `func(http.Handler) http.Handler` middleware with `arc.WithMiddleware(mw...)` when constructing `arc.New(...)`. App middleware runs inside `CrossOriginProtection` on every request handled by `App` (pages, `NotFoundPage`, actions, static assets, and custom `app.Handle` routes), and runs once per request even during action revalidation.

Attach route-scoped middleware with `arc.Use(...)` on any `arc.Layout` or `arc.Page`:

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
- Whenever `Cache-Control` is emitted (and is not `no-store`), `arc` appends `Accept`, `X-Arc-Loaded`, and `X-Arc-Only` to `Vary` so caches never confuse HTML, NDJSON, or partial payloads.
- Call `w.ClearClientCache()` from any loader or action (for example on logout or tenant switching) to emit `X-Arc-Clear-Cache: 1` and purge all client route caches, prefetches, query caches, and history snapshots.
- Framing headers (`Content-Type`, `Content-Length`, `Transfer-Encoding`) are protected from user writes, and `500` responses never emit loader cache headers.

## Status Errors, Error Boundaries, and 404 Catch-All

Return `arc.NotFound("post not found")`, `arc.Unauthorized("sign in")`, `arc.Forbidden("members only")`, or `arc.Error(status, message)` from any loader. Succeeded parent layouts remain mounted while the failing route renders its error boundary with the real HTTP status code (`404`, `401`, `403`, etc.).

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

Attach `arc.Meta` to any layout or page. Child metadata fields override parent fields, `TitleTemplate` (such as `"%s · Arc"`) formats descendant page titles across both initial HTML and soft navigations (including reused layouts), `Meta` tags merge by `Name`/`Property`, and `Links` accumulate from root to leaf:

```go
root := arc.Layout(app, "/", "root", loadRoot,
    arc.Meta(func(s SiteData) arc.Head {
        return arc.Head{
            Title:         "Arc Blog",
            TitleTemplate: "%s · Arc Blog",
            Lang:          "en",
            Links:         []arc.HeadLink{{Rel: "icon", Href: "/favicon.ico"}},
        }
    }),
)

arc.Page(app, "/posts/{slug}", "post", loadPost,
    arc.Parent(root),
    arc.Meta(func(p PostData) arc.Head {
        return arc.Head{
            Title:         p.Title, // renders as "<p.Title> · Arc Blog"
            Description:   p.Description,
            Robots:        "index, follow",
            Canonical:     "https://example.com/posts/" + p.Slug,
            OGTitle:       p.Title,
            OGDescription: p.Description,
            OGType:        "article",
            OGURL:         "https://example.com/posts/" + p.Slug,
            TwitterCard:   "summary_large_image",
            JSONLD:        map[string]any{"@context": "https://schema.org", "@type": "Article", "headline": p.Title},
        }
    }),
)
```

`arc.Head` also supports `Dir`, `HTMLClass`, `Meta []arc.HeadTag`, `Links []arc.HeadLink`, and `JSONLD` (escaped safely for `<script type="application/ld+json">` and tagged with your CSP nonce when `arc.WithCSPNonce` is set).

## Redirects

Return `arc.Redirect(path, status)` from any loader. `arc` validates that the target is a safe relative path (blocking external and protocol-relative open redirects):

- On initial HTML `GET`: sends a standard HTTP redirect (`302`/`303`).
- On soft navigation (`Accept: application/x-ndjson`): sends `{"kind":"redirect","location":"/login"}` and navigates cleanly on the client.

## Typed Read-Only Queries (`arc.Query`)

Register cacheable, read-only `GET` RPC endpoints at `GET /_arc/query/{name}` for typeahead search, combobox options, and drilldowns without triggering route revalidation:

```go
type SearchInput struct {
    Q     string   `json:"q"`
    Limit int      `json:"limit"`
    Tags  []string `json:"tags"`
}

arc.Query(app, "users.search", func(ctx context.Context, w *arc.Responder, r *http.Request, in SearchInput) ([]User, error) {
    return db.SearchUsers(ctx, in.Q, in.Limit, in.Tags)
}, arc.QueryCache(arc.CacheControl{Public: true, MaxAge: 30 * time.Second}))
```

Query inputs decode from URL query parameters using the same typed rules as form decoding (`string`, numbers, `bool`, slices, pointers, `encoding.TextUnmarshaler`). Attach middleware with `arc.WithQueryMiddleware(...)` or `arc.QueryUse(...)`. `WriteTypes` emits `ArcQueries` for end-to-end typing with `useQuery("users.search", { q, limit }, { staleTime, enabled })`.

## Selective Soft Navigation, Caching, and Prefetching

For every layout in a route chain, Go computes a deterministic instance key from its path wildcards (for example `project:id=42`) and includes `layoutKeys` in the initial payload. When the user clicks `<Link to="/projects/42/settings">`, the client sends:

- `Accept: application/x-ndjson`
- `X-Arc-Loaded: root,project:id=42`

Go skips every layout whose key matches (`root` and `project`), runs only `settings`, and streams NDJSON. Navigating to `/projects/99/tasks` sends `project:id=42`, which does not match `id=99`, so Go automatically reloads `project`.

Enable link prefetching with `<Link prefetch="intent" | "render">` (default `"none"`) or the `usePrefetch()` hook:

- `prefetch="intent"` prefetches on hover or focus after a short debounce (60 ms).
- `prefetch="render"` prefetches via `IntersectionObserver` when the link enters the viewport (skipped when `navigator.connection.saveData` is enabled).
- Prefetch requests send `X-Arc-Prefetch: 1`, deduplicate in-flight streams when clicked, respect a bounded LRU cache (16 entries, 30 s TTL), and clear automatically on actions, `revalidate()`, and `arc dev` reloads.

Opt into client-side SWR route caching on `<ArcProvider staleTime={5000} gcTime={300000}>` (disabled by default with `staleTime={0}`): fresh hits navigate immediately with zero network requests, and stale hits within `gcTime` render immediately while revalidating in the background. Any response carrying `X-Arc-Clear-Cache: 1` (`w.ClearClientCache()`) purges the route SWR cache, prefetch cache, query cache, and history snapshots.

## Reading Route Data and Router Ergonomics on the Client

```tsx
const data = useLoaderData();                // data of the route that renders this component
const root = useLoaderData("root");          // data of any route in the active chain
const params = useParams();                  // { id: "42" } for /projects/{id}/tasks
const [searchParams, setSearchParams] = useSearchParams();
const href = useHref();                      // href("tasks", { params: { id: "42" }, search: { tab: "open" } })
const {
  url, pathname, search, hash, chain,
  navigating, delayedPending, pendingUrl, error,
  navigate, revalidate,
} = useNavigation();
const prefetch = usePrefetch();
```

- `useLoaderData(routeID)` and `useParams(routeID)` throw if `routeID` is not in the active chain.
- **Structured typed links & `<NavLink>`:** Pass either `to="/projects/42/tasks"` or structured `route`, `params`, `search`, and `hash` props to `<Link>` and `<NavLink>` (backed by `ArcParams` and initial route patterns; see `useHref` above). `<NavLink end>` computes segment-boundary `isActive` / `isPending` state and sets `aria-current="page"`.
- **Scroll restoration & view transitions:** Push navigations scroll to top (disable with `scroll={false}`), `popstate` restores saved scroll coordinates, and `<Link viewTransition>` / `navigate(url, { viewTransition: true })` wraps commits in `document.startViewTransition` when supported.
- **Anti-flicker pending UI:** `delayedPending` waits `pendingMs` (default `150 ms`) before turning true and stays true for at least `pendingMinMs` (default `300 ms`), configurable on `<ArcProvider>`.
- **Shallow routing, snapshots, & blockers:** Call `navigate(url, { shallow: true })` or `setSearchParams(next, { shallow: true })` to update the URL without re-running Go loaders; preserve ephemeral UI state across Back/Forward with `useSnapshot(key, value, restore)`; guard unsaved forms with `useBlocker(isDirty)`.
- **Scoped reloads, viewport loading, & polling:** Call `revalidate({ only: ["tasks"] })` to reload specific route IDs while still running full-chain route middleware; defer below-the-fold route loads with `<WhenVisible only="comments" fallback={...}>`; poll safely without overlap or background tab traffic with `usePoll(intervalMs, { only, pauseInBackground: true })`.
- `error` is set when a soft navigation or revalidation fails, for example with HTTP 404 or 500, and is cleared by the next successful one.
- A route ID that Go returns but `defineRoutes` does not contain throws an error that names the route.
- Soft navigation updates `<title>` (including inherited `TitleTemplate`), `<html>` attributes (`Lang`, `Dir`, `HTMLClass`), standard SEO/OpenGraph/Twitter tags, and arc-managed `Meta`, `Links`, and `JSONLD` elements without disturbing non-arc tags. Fields from layouts that the navigation did not reload stay in effect.
