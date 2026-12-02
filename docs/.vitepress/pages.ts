// The guides in docs/, in reading order. The sidebar, llms.txt, and llms-full.txt all come from this list.
export const pages = [
  { id: "getting-started", title: "Getting Started", summary: "Install Go module and React 19 client, configure arcVite, run dev HMR, and build a single static binary." },
  { id: "routing-and-loaders", title: "Routing and Loaders", summary: "Nested Layout/Page routes on net/http.ServeMux, parallel loaders, dynamic Head metadata, redirects, and X-Arc-Loaded soft navigation." },
  { id: "streaming-defer", title: "Streaming with Defer[T]", summary: "Schedule slow Go goroutines with arc.Async(ctx, fn) and consume Promise<T> via React 19 use() inside Suspense." },
  { id: "actions-and-csrf", title: "Actions and CSRF Protection", summary: "Typed POST /_arc/action/{name} handlers, http.CrossOriginProtection, ActionError 422 vs 500, single-round-trip revalidation, and 303 form fallback." },
  { id: "typegen-and-vite", title: "Typegen and Vite Integration", summary: "Zero-AST reflect.TypeFor TypeScript generation and automatic .go watch syncing via @yarlson/arc/vite." },
  { id: "dev-tools", title: "Dev Server and Dev Tools", summary: "arc dev live reload with request holding and loader revalidation, dev-mode error overlay, dev tools panel, server logging, and arc typegen/build/doctor." },
  { id: "deployment", title: "Deployment", summary: "Embed Vite dist with //go:embed, immutable /assets/* caching, CGO_ENABLED=0 cross-compilation, and FROM scratch containers." },
];

export const base = "/arc/";
export const siteURL = `https://yarlson.github.io${base}`;
