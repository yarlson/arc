# @yarlson/arc

React 19 client runtime and Vite plugin for [`github.com/yarlson/arc`](https://github.com/yarlson/arc).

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
import type { ArcActions, ArcRoutes } from "./arc.gen";

const { useLoaderData, useAction } = createTypedHooks<ArcRoutes, ArcActions>();
```

Full documentation: https://yarlson.github.io/arc/
