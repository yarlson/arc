# Actions and CSRF Protection

Register typed mutations with `arc.Action`:

```go
type CreateTaskInput struct {
    Title string `json:"title"`
}

type CreateTaskOutput struct {
    ID string `json:"id"`
}

arc.Action(app, "tasks.create", func(ctx context.Context, w *arc.Responder, r *http.Request, in CreateTaskInput) (CreateTaskOutput, error) {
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

- **CSRF protection:** `app.Handler()` wraps all routes with Go 1.27's `http.NewCrossOriginProtection()`, rejecting cross-site `POST` requests with `403 Forbidden`. Allow trusted cross-origin callers with `arc.WithTrustedOrigins("https://trusted.example")` (invalid origin syntax panics at startup).
- **Content Security Policy nonces:** Pass `arc.WithCSPNonce(func(r *http.Request) string { ... })` alongside middleware that sets `Content-Security-Policy` to attach an escaped `nonce="..."` attribute to every `<script>` tag `arc` renders (shell, JSON-LD, streamed deferred chunks, and dev error pages).
- **Body size limits:** Every action enforces `http.MaxBytesReader` (default 1 MiB, configurable with `arc.WithMaxActionBytes(n)`) and cleans up multipart temp files on return.
- **Explicit error separation:** Return `arc.ActionError("message")` for user-facing `422 Unprocessable Entity` validation errors. All other errors, and panics, return `500 Internal Server Error` with a generic `"action failed"` message. `arc` logs the real error with the action name and registration `file:line`; in [dev mode](dev-tools.md) the client also gets it for the error overlay.
- **Safe redirects:** `arc.Redirect` rejects external and protocol-relative URLs with `400 Bad Request`.

## Single-Round-Trip and Scoped Revalidation

When called from React (`<Form action="tasks.create">`, `useAction("tasks.create")`, or `useFetcher()`), the client sends `Accept: application/x-ndjson` and `X-Arc-Route`. After the action succeeds, Go re-runs the active route's loaders and streams `action`, `init`, and `defer` frames in the same HTTP response.

Control revalidation per call when a full reload is unnecessary:

- Skip revalidation with `submit(input, { revalidate: false })` or `<Form action="..." revalidate={false}>` (sends `X-Arc-Revalidate: none` and returns only the `action` frame).
- Revalidate specific route IDs with `submit(input, { revalidate: ["tasks"] })` or `<Form action="..." revalidate={["tasks"]}>` (sends `X-Arc-Only: tasks`).
- Use `useFetcher()` for independent, concurrent non-navigating action submissions (`fetcher.submit(...)`) and read-only query loads (`fetcher.load(...)`) on individual list rows or popovers.

## Field Validation Errors and Form State

Return `arc.ActionFieldErrors("validation failed", map[string]string{"title": "title is required"})` for per-field `422` validation errors. On the client:

- `useAction("tasks.create")` returns `{ submit, pending, error, fieldErrors, data, reset }`.
- `<Form action="tasks.create" resetOnSuccess onResult={...}>` provides `{ pending, error, fieldErrors }` to child components via `useFormState()`. In `createTypedHooks`, `onResult` receives the typed `ActionResult<Out>`.

## Multipart File Uploads

`<Form encType="multipart/form-data">` (or any `<Form>` containing a file input) and `useAction().submit(formData)` send `FormData` directly without stripping files. On the Go side, decode uploaded files directly into action input structs using `*multipart.FileHeader` or `[]*multipart.FileHeader` (mapped to `File | null` and `File[]` by typegen), or read `r.FormFile(...)` / `r.MultipartForm`. All uploads run behind `CrossOriginProtection`, `MaxBytesReader`, and automatic temp-file cleanup.

## Cookies, Headers, and Action Middleware

Actions receive `w *arc.Responder` and can call `w.SetCookie(cookie)`, `w.SetHeader(key, value)`, and `w.ClearClientCache()` to set/clear session cookies and purge client caches on login/logout. Cookies set or deleted by an action are propagated into the same-round-trip revalidation request so loaders immediately see the updated session state.

Attach middleware globally with `arc.WithActionMiddleware(mw...)` or per action with `arc.ActionUse(mw...)`.

## React 19 `useOptimistic` and `usePendingActions`

Inside `startTransition(async () => { addOptimistic(...); await create.submit(...); })`, `arc` commits the revalidated loader state before `submit` resolves, so `useOptimistic` transitions smoothly to confirmed server data and reverts automatically on `422`/`500`. Use `usePendingActions()` to read in-flight `{ id, name, payload }` mutations from sibling components such as navigation sidebars.

## Progressive Enhancement (No JS)

`<Form action="tasks.create">` renders a standard `<form method="POST" action="/_arc/action/tasks.create">`. With JavaScript disabled, Go decodes `application/x-www-form-urlencoded` or `multipart/form-data` fields (including checkboxes, numbers, and files), runs the exact same action, applies response cookies/headers, and replies with `303 See Other`.
