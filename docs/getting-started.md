# Getting Started

`arc` pairs a stdlib-first, pure-Go (`CGO_ENABLED=0`) backend with a React 19 frontend. Vite compiles the frontend at build time, and Go embeds the resulting assets into one static binary.

## Prerequisites

- Go 1.27 or newer
- Bun or Node.js (build and dev time only; not needed in production)

## 1. Install the Go module and React client

```bash
go get github.com/yarlson/arc@v0.1.0
```

In your frontend directory (`web/`):

```bash
npm install @yarlson/arc@^0.1.0 react@^19 react-dom@^19
# or
bun add @yarlson/arc@^0.1.0 react@^19 react-dom@^19
```

## 2. Define routes and actions in Go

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

## 3. Configure Vite with `arcVite`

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

`arcVite` configures `build.manifest: true`, enables dev CORS, proxies `/_arc` actions, sends browser visits on the Vite port to the Go server, and regenerates `src/arc.gen.ts` whenever a `.go` file changes.

## 4. Mount React 19 with typed hooks

```tsx
import { createRoot } from "react-dom/client";
import { ArcProvider, createTypedHooks, defineRoutes } from "@yarlson/arc";
import type { ArcActions, ArcRoutes } from "./arc.gen";

const { useLoaderData } = createTypedHooks<ArcRoutes, ArcActions>();
```

## 5. Run in dev or build a single binary

```bash
# Development (two terminals or `make dev-tasks`)
go run ./examples/tasks -dev http://localhost:5173
cd examples/tasks/web && bun run dev

# Production single binary (zero CGO, zero Node/Bun)
cd examples/tasks/web && bun run build
cd ../../..
CGO_ENABLED=0 go build -o tasks ./examples/tasks
./tasks
```

The next release adds `arc dev`, a one-command dev server with Go live reload. See [Dev Server and Dev Tools](dev-tools.md).
