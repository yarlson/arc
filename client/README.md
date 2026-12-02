# @yarlson/arc

React 19 client runtime and Vite plugin for [`github.com/yarlson/arc`](https://github.com/yarlson/arc) — fullstack React apps with a Go backend, end-to-end TypeScript types, and single-binary deployment.

## Install

```bash
npm install @yarlson/arc react@^19 react-dom@^19
```

## Vite Plugin (`@yarlson/arc/vite`)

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

## Client Runtime (`@yarlson/arc`)

```tsx
import { createRoot } from "react-dom/client";
import { ArcProvider, Form, Link, Outlet, createTypedHooks, defineRoutes } from "@yarlson/arc";
import type { ArcActions, ArcParams, ArcPath, ArcRoutes } from "./arc.gen";

const { useLoaderData, useAction, useParams, Link, Form } =
  createTypedHooks<ArcRoutes, ArcActions, ArcParams, ArcPath>();
```

## Dev Tools (`@yarlson/arc/devtools`)

In `vite dev`, `arcVite` imports `@yarlson/arc/devtools` into your entry module. While the Go server runs in dev mode, `ArcProvider` then shows an error overlay and a dev tools panel. `vite build` never adds the import, so production bundles contain no dev tools code. Without the plugin, add `if (import.meta.env.DEV) import("@yarlson/arc/devtools");` to your entry.

Full documentation: https://yarlson.github.io/arc/
