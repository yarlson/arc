# Typegen and Vite Integration

`arc` generates TypeScript definitions directly from Go's compiled types using `reflect.TypeFor`—no AST parser and no external Go tools.

## Generating Types

Add a `-typegen` flag in `main.go`:

```go
if *typegenPath != "" {
    if err := app.WriteTypesFile(*typegenPath); err != nil {
        log.Fatal(err)
    }
    return
}
```

Running `go run . -typegen web/src/arc.gen.ts` emits interfaces in under 1 ms:

| Go Type | TypeScript Output |
| :--- | :--- |
| `string`, `[]byte`, `time.Time` | `string` |
| `int*`, `uint*`, `float*` | `number` |
| `bool` | `boolean` |
| `*T` | `T \| null` |
| `omitempty` / `omitzero` | optional property (`?`) |
| `json:"-"` | omitted |
| `arc.Defer[T]` | `Promise<T>` |
| anonymous embedded struct | flattened fields |

> **Unreleased.** This needs a release of `github.com/yarlson/arc` and `@yarlson/arc` newer than v0.1.0. It is not in v0.1.0.

The file also contains `ArcParams`, the path parameters of each route, and `ArcPath`, a template literal type that matches the URL of every page:

```ts
export interface ArcParams {
  "project": { id: string };
  "tasks": { id: string };
}

export type ArcPath = `/` | `/projects/${string}/tasks`;
```

## Typed Hooks and Components

> **Unreleased.** This needs a release of `github.com/yarlson/arc` and `@yarlson/arc` newer than v0.1.0. It is not in v0.1.0.

Pass the generated types to `createTypedHooks`:

```tsx
const { useLoaderData, useAction, useParams, Link, Form } =
  createTypedHooks<ArcRoutes, ArcActions, ArcParams, ArcPath>();

const project = useLoaderData("project"); // ProjectData, also from a child route
const { id } = useParams("tasks");        // { id: string }
<Link to={`/projects/${id}/settings`}>Settings</Link> // must match ArcPath, optionally with ?query or #hash
<Form action="tasks.create">…</Form>       // must be a key of ArcActions
```

`ArcParams` and `ArcPath` are optional. `createTypedHooks<ArcRoutes, ArcActions>()` still works.

## Automatic Dev Sync with `arcVite`

```ts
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

During `vite dev`, creating, changing, or deleting a `.go` file in `goDir` runs `-typegen` once per burst of saves. Test files do not trigger it. During `vite build`, `arcVite` generates fresh types first and emits `.vite/manifest.json` + hashed assets into `dist/`.

In dev, `arcVite` also sets `server.origin` so that CSS asset URLs point at Vite, lets only `goOrigin` read Vite responses (CORS), and redirects a browser that opens the Vite port to `goOrigin`. Under [`arc dev`](dev-tools.md), Vite instead runs under the base `/_arc/vite/` on the page's own origin. Typegen always builds for the machine it runs on, even when `GOOS` or `GOARCH` are set. [`arc dev` and `arc build`](dev-tools.md) run typegen themselves and set `ARC_SKIP_TYPEGEN=1`, so the plugin skips it.

To check in CI that `arc.gen.ts` matches the Go types, run `go tool arc typegen -check`.
