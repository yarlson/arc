.PHONY: help check test test-go test-client typegen build-examples build-docs dev-tasks dev-blog dev-docs

help: ## Show available targets
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

check: test build-examples build-docs ## Run all tests, builds, and typechecks

test: test-go test-client ## Run Go and React client tests

test-go: ## Run Go tests with CGO_ENABLED=0, -race, and go vet
	CGO_ENABLED=0 go test -count=1 ./...
	go test -race -count=1 ./...
	go vet ./...

test-client: ## Typecheck, build, and test the React 19 client package
	cd client && bun install --frozen-lockfile && bun run typecheck && bun run build && bun test

typegen: ## Regenerate TypeScript definitions for all examples
	go run ./examples/tasks -typegen examples/tasks/web/src/arc.gen.ts
	go run ./examples/blog -typegen examples/blog/web/src/arc.gen.ts

build-examples: ## Build frontend assets and single-binary CGO_ENABLED=0 examples
	cd examples/tasks/web && bun install --frozen-lockfile && bun run build && bun run typecheck
	cd examples/blog/web && bun install --frozen-lockfile && bun run build && bun run typecheck
	touch examples/tasks/web/dist/.gitkeep examples/blog/web/dist/.gitkeep
	mkdir -p bin
	CGO_ENABLED=0 go build -o bin/tasks ./examples/tasks
	CGO_ENABLED=0 go build -o bin/blog ./examples/blog

build-docs: ## Typecheck and build the VitePress docs site, llms.txt, and Markdown copies
	cd docs && bun install --frozen-lockfile && bun run typecheck && bun run build

dev-tasks: ## Run tasks example with arc dev on :8080 (Go live reload + Vite HMR)
	go run ./cmd/arc dev -pkg ./examples/tasks -web examples/tasks/web -addr 127.0.0.1:8080

dev-blog: ## Run blog example with arc dev on :8081 (Go live reload + Vite HMR)
	go run ./cmd/arc dev -pkg ./examples/blog -web examples/blog/web -addr 127.0.0.1:8081

dev-docs: ## Run the web docs site locally
	cd docs && bun run dev
