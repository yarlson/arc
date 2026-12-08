# AGENTS.md

Instructions for coding agents working in `github.com/yarlson/arc`.

## Architecture & Hard Invariants

- **Stdlib-first Go 1.27 backend (`CGO_ENABLED=0`):** Prefer the standard library. Add an external Go dependency only when it removes more complexity than it adds, and say why in the change. Never add CGO, Node/Bun runtime requirements in production, or embedded JS engines (`goja`, V8, QuickJS).
- **React 19 frontend (`client/`):** Compiled to ESM (`dist/*.js` + `dist/*.d.ts`) via `tsc -p tsconfig.build.json`. The Vite plugin (`client/src/vite.mjs` + `client/src/vite.d.ts`) must stay plain ESM so Node-hosted Vite can load it from `node_modules` without type-stripping errors.
- **No `103 Early Hints`:** Emit `Link: <...>; rel=modulepreload` on `200 OK`, not `103`, because `httptest.ResponseRecorder` latches `wroteHeader` on `103` and rejects the body.
- **Security boundaries:**
  - All `POST /_arc/action/*` endpoints run behind Go's `http.CrossOriginProtection` and `http.MaxBytesReader`.
  - Return `arc.ActionError("...")` for user-facing `422` errors; all other errors return `500` with `"action failed"` (never leak raw internal errors).
  - Validate all loader and action redirects with `sanitizeRelativePath` to block open redirects.
  - Escape `<`, `>`, `&`, `\u2028`, and `\u2029` in inline `<script>` JSON payloads.
  - Never set `Cache-Control: immutable` on 404s or `/assets/` directory listings.
  - Send error details, stack traces, loader timings, and `/_arc/dev/manifest` only in dev mode (`WithDevServer`). Production responses keep the generic messages.

## Repository Layout

- `app.go`, `route.go`, `defer.go`, `action.go`, `response.go`, `errors.go`, `cache.go`, `hooks.go`, `typegen.go`, `assets.go` — core Go framework + `*_test.go`.
- `arctest/` — stdlib-only test helpers (`RunLoader`, `DecodeNDJSON`).
- `dev.go` — dev mode: failure logging, panic location and source snippet, dev error responses, and the route manifest.
- `run.go` — `App.Run`: the `-addr`/`-dev`/`-typegen` flags and `ARC_*` environment variables that `cmd/arc` relies on.
- `cmd/arc/` — `arc dev` supervisor (one-port proxy for the app and Vite, Go file watcher, rebuild, Vite process), `arc typegen`, `build`, `doctor`, and `new` (project template in `cmd/arc/template/`).
- `client/` — `@yarlson/arc` React 19 runtime, the `@yarlson/arc/devtools` subpath (`devtools.tsx`, `devtrace.ts`; registers itself with the router), and the `@yarlson/arc/vite` plugin, which imports the dev tools only in `vite dev`. The core router must not import the dev tools, so production bundles stay free of them.
- `examples/tasks/`, `examples/blog/` — standalone single-binary example apps with E2E tests.
- `docs/` — canonical markdown guides (single source of truth). They must read well on GitHub, so keep the H1 as the title and link other guides as `guide.md`.
- `docs/.vitepress/` — VitePress docs site for GitHub Pages. `theme/` holds the arc brand styling and the home page (`ArcHome.vue`); logo files are in `docs/public/brand/`. `pages.ts` lists the guides in order; the build also writes `llms.txt`, `llms-full.txt`, `SKILL.md`, and a Markdown copy of each guide. A dead link fails the build.
- `skills/arc/SKILL.md` — installable Agent Skill for building apps with `arc`.

## Verification

Run `make check` before finishing any change:

```bash
make check
```

The examples install the published `@yarlson/arc` from npm, not `client/`. Client changes reach the examples only after a release.

This runs `CGO_ENABLED=0 go test ./...`, `go test -race ./...`, `go vet ./...`, client typecheck/build/tests, both example builds, and the docs + `llms.txt` build.
