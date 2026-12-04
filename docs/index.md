---
layout: page
title: arc
titleTemplate: Fullstack React with a Go backend
sidebar: false
aside: false
---

<ArcHome>
<template #go>

```go
type TasksData struct {
    Tasks []Task           `json:"tasks"`
    Stats arc.Defer[Stats] `json:"stats"`
}

arc.Page(app, "/projects/{id}/tasks", "tasks", loadTasks)

func loadTasks(ctx context.Context, w *arc.Responder, r *http.Request) (TasksData, error) {
    id := r.PathValue("id")
    return TasksData{
        Tasks: store.List(id),
        Stats: arc.Async(ctx, func(ctx context.Context) (Stats, error) {
            return store.Stats(ctx, id)
        }),
    }, nil
}
```

</template>
<template #react>

```tsx
function TasksPage() {
  const { tasks, stats } = useLoaderData("tasks");

  return (
    <>
      <TaskList tasks={tasks} />
      <Suspense fallback={<p>Counting…</p>}>
        <StatsBar promise={stats} />
      </Suspense>
    </>
  );
}
```

</template>
</ArcHome>
