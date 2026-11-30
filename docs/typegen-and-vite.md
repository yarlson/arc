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

During `vite dev`, saving any `.go` file in `goDir` triggers `-typegen` automatically. During `vite build`, `arcVite` generates fresh types first and emits `.vite/manifest.json` + hashed assets into `dist/`.
