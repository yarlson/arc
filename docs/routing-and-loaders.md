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

1. Go runs `loadRoot`, `loadProject`, and `loadTasks` in parallel goroutines.
2. Each loader receives the request `context.Context` and `*http.Request` (with `r.PathValue("id")` populated by `http.ServeMux`).
3. If any loader panics, `arc` recovers the panic and returns HTTP 500 without crashing the server or leaking stack details.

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

## Selective Soft Navigation

When the user clicks `<Link to="/projects/42/settings">`, the client sends:

- `Accept: application/x-ndjson`
- `X-Arc-Loaded: root`

Go skips the already-loaded root layout loader, runs only the newly needed segments, and streams NDJSON. React swaps `<Outlet />` while preserving mounted layout state.
