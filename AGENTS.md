# AGENTS.md

Instructions for coding agents working in `github.com/yarlson/arc`.

## Architecture & Hard Invariants

- **Pure Go 1.27 stdlib backend (`CGO_ENABLED=0`):** Never add external Go dependencies, CGO, Node/Bun runtime requirements in production, or embedded JS engines (`goja`, V8, QuickJS).
- **React 19 frontend (`client/`):** Compiled to ESM (`dist/*.js` + `dist/*.d.ts`) via `tsc -p tsconfig.build.json`. The Vite plugin (`client/src/vite.mjs` + `client/src/vite.d.ts`) must stay plain ESM so Node-hosted Vite can load it from `node_modules` without type-stripping errors.
- **No `103 Early Hints`:** Emit `Link: <...>; rel=modulepreload` on `200 OK`, not `103`, because `httptest.ResponseRecorder` latches `wroteHeader` on `103` and rejects the body.
- **Security boundaries:**
  - All `POST /_arc/action/*` endpoints run behind Go's `http.CrossOriginProtection` and `http.MaxBytesReader`.
  - Return `arc.ActionError("...")` for user-facing `422` errors; all other errors return `500` with `"action failed"` (never leak raw internal errors).
  - Validate all loader and action redirects with `sanitizeRelativePath` to block open redirects.
  - Escape `<`, `>`, `&`, `\u2028`, and `\u2029` in inline `<script>` JSON payloads.
  - Never set `Cache-Control: immutable` on 404s or `/assets/` directory listings.

## Repository Layout

- `app.go`, `route.go`, `defer.go`, `action.go`, `typegen.go`, `assets.go` — core Go framework + `*_test.go`.
- `client/` — `@yarlson/arc` React 19 runtime and `@yarlson/arc/vite` plugin.
- `examples/tasks/`, `examples/blog/` — standalone single-binary example apps with E2E tests.
- `docs/` — canonical markdown guides (single source of truth).
- `docs/web/` — static React 19 docs site (also generates `llms.txt`, `llms-full.txt`, and `/docs/*.md` for GitHub Pages).
- `skills/arc/SKILL.md` — installable Agent Skill for building apps with `arc`.

## Verification

Run `make check` before finishing any change:

```bash
make check
```

This runs `CGO_ENABLED=0 go test ./...`, `go test -race ./...`, `go vet ./...`, client typecheck/build/tests, both example builds, and the docs + `llms.txt` build.
