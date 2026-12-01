# Actions and CSRF Protection

Register typed mutations with `arc.Action`:

```go
type CreateTaskInput struct {
    Title string `json:"title"`
}

type CreateTaskOutput struct {
    ID string `json:"id"`
}

arc.Action(app, "tasks.create", func(ctx context.Context, r *http.Request, in CreateTaskInput) (CreateTaskOutput, error) {
    if strings.TrimSpace(in.Title) == "" {
        return CreateTaskOutput{}, arc.ActionError("title is required")
    }
    id, err := db.CreateTask(ctx, in.Title)
    if err != nil {
        return CreateTaskOutput{}, err // returns HTTP 500 without leaking raw DB errors
    }
    return CreateTaskOutput{ID: id}, nil
})
```

## Security Defaults

- **CSRF protection:** `app.Handler()` wraps all routes with Go 1.27's `http.NewCrossOriginProtection()`, rejecting cross-site `POST` requests with `403 Forbidden`.
- **Body size limits:** Every action enforces `http.MaxBytesReader` (default 1 MiB, configurable with `arc.WithMaxActionBytes(n)`) and cleans up multipart temp files on return.
- **Explicit error separation:** Return `arc.ActionError("message")` for user-facing `422 Unprocessable Entity` validation errors. All other errors, and panics, return `500 Internal Server Error` with a generic `"action failed"` message. `arc` logs the real error with the action name and registration `file:line`; in [dev mode](dev-tools.md) the client also gets it for the error overlay.
- **Safe redirects:** `arc.Redirect` rejects external and protocol-relative URLs with `400 Bad Request`.

## Single-Round-Trip Revalidation

When called from React (`<Form action="tasks.create">` or `useAction("tasks.create")`), the client sends `Accept: application/x-ndjson` and `X-Arc-Route`. After the action succeeds, Go re-runs the active route's loaders and streams `action`, `init`, and `defer` frames in the same HTTP response.

## Progressive Enhancement (No JS)

`<Form action="tasks.create">` renders a standard `<form method="POST" action="/_arc/action/tasks.create">`. With JavaScript disabled, Go decodes `application/x-www-form-urlencoded` fields (including checkboxes and numbers), runs the exact same action, and replies with `303 See Other`.
