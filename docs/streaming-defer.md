# Streaming with Defer[T]

Slow queries do not need to block initial page paint. Wrap any field in `arc.Defer[T]` and schedule it with `arc.Async(ctx, fn)`.

## Server Side (Go)

```go
type TasksData struct {
    Tasks []Task           `json:"tasks"`
    Stats arc.Defer[Stats] `json:"stats"`
}

func loadTasks(ctx context.Context, w *arc.Responder, r *http.Request) (TasksData, error) {
    tasks, err := db.ListTasks(ctx)
    if err != nil {
        return TasksData{}, err
    }
    return TasksData{
        Tasks: tasks,
        Stats: arc.Async(ctx, func(ctx context.Context) (Stats, error) {
            return db.ComputeSlowStats(ctx)
        }),
    }, nil
}
```

How `arc.Async` executes:

1. Immediately returns a `Defer[Stats]` value that marshals to `{"$defer": 1}`.
2. Go flushes the initial HTML shell (`window.__ARC_INIT__`) or NDJSON `init` frame right away.
3. When the goroutine finishes, Go flushes `<script>__ARC_PUSH__(...)</script>` (initial GET) or a `{"kind":"defer",...}` NDJSON line (soft nav / action revalidation).
4. If the client disconnects mid-stream, `r.Context()` cancels every in-flight `Async` goroutine.
5. If an `Async` goroutine panics or returns an error, Go emits a sanitized `{"ok":false,"error":"deferred load failed"}` frame instead of crashing or hanging.

## Client Side (React 19)

`arc` generates `stats: Promise<Stats>` in `arc.gen.ts`. Pass it directly into `React.use()` inside `<Suspense>`:

```tsx
function StatsBadge({ promise }: { promise: Promise<Stats> }) {
  const stats = use(promise);
  return <p>Done: {stats.completed} / {stats.total}</p>;
}

function TasksPage() {
  const data = useLoaderData("tasks");
  return (
    <Suspense fallback={<p>Loading stats...</p>}>
      <StatsBadge promise={data.stats} />
    </Suspense>
  );
}
```
