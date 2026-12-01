# Getting Started

`arc` pairs a stdlib-first, pure-Go (`CGO_ENABLED=0`) backend with a React 19 frontend. Vite compiles the frontend at build time, and Go embeds the resulting assets into one static binary.

## Prerequisites

- Go 1.27 or newer
- Bun or Node.js (build and dev time only; not needed in production)

## 1. Install the Go module and React client

```bash
go get github.com/yarlson/arc@v0.2.0
```

In your frontend directory (`web/`):

```bash
npm install @yarlson/arc@^0.2.0 react@^19 react-dom@^19
# or
bun add @yarlson/arc@^0.2.0 react@^19 react-dom@^19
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
log.Fatal(app.Run(":8080")) // -addr, -dev, and -typegen for arc dev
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

`arcVite` configures `build.manifest: true`, lets the Go origin read Vite responses (CORS), proxies `/_arc` actions, sends browser visits on the Vite port to the Go server, and regenerates `src/arc.gen.ts` whenever a `.go` file changes.

## 4. Mount React 19 with typed hooks

```tsx
import { createRoot } from "react-dom/client";
import { ArcProvider, createTypedHooks, defineRoutes } from "@yarlson/arc";
import type { ArcActions, ArcParams, ArcPath, ArcRoutes } from "./arc.gen";

const { useLoaderData } = createTypedHooks<ArcRoutes, ArcActions, ArcParams, ArcPath>();
```

`arc dev` and `arcVite` regenerate `src/arc.gen.ts` from your Go types. In `vite dev`, `arcVite` also loads the arc dev tools and error overlay.

## 5. Run in dev or build a single binary

```bash
# Install the arc command as a Go tool (once per module)
go get -tool github.com/yarlson/arc/cmd/arc

# Development: Go and Vite on http://localhost:8080, Go rebuilds on save
go tool arc dev

# Production single binary (zero CGO, zero Node/Bun)
go tool arc build -o app
./app
```

In this repository, `make dev-tasks` and `make dev-blog` run the examples with `arc dev`. To start a new project instead, run `go run github.com/yarlson/arc/cmd/arc@v0.2.0 new hello`. See [Dev Server and Dev Tools](dev-tools.md) for `arc dev`, the error overlay, and the dev tools.
