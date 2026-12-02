import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webDir = path.resolve(__dirname, "..");
const docsDir = path.resolve(webDir, "..");
const publicDir = path.join(webDir, "public");
const publicDocsDir = path.join(publicDir, "docs");

const BASE_URL = "https://yarlson.github.io/arc";

const PAGES = [
  { file: "getting-started.md", title: "Getting Started", summary: "Install Go module and React 19 client, configure arcVite, run dev HMR, and build a single static binary." },
  { file: "routing-and-loaders.md", title: "Routing and Loaders", summary: "Nested Layout/Page routes on net/http.ServeMux, parallel loaders, dynamic Head metadata, redirects, and X-Arc-Loaded soft navigation." },
  { file: "streaming-defer.md", title: "Streaming with Defer[T]", summary: "Schedule slow Go goroutines with arc.Async(ctx, fn) and consume Promise<T> via React 19 use() inside Suspense." },
  { file: "actions-and-csrf.md", title: "Actions and CSRF Protection", summary: "Typed POST /_arc/action/{name} handlers, http.CrossOriginProtection, ActionError 422 vs 500, single-round-trip revalidation, and 303 form fallback." },
  { file: "typegen-and-vite.md", title: "Typegen and Vite Integration", summary: "Zero-AST reflect.TypeFor TypeScript generation and automatic .go watch syncing via @yarlson/arc/vite." },
  { file: "dev-tools.md", title: "Dev Server and Dev Tools", summary: "arc dev live reload with request holding and loader revalidation, dev-mode error overlay, dev tools panel, server logging, and arc typegen/build/doctor." },
  { file: "deployment.md", title: "Deployment", summary: "Embed Vite dist with //go:embed, immutable /assets/* caching, CGO_ENABLED=0 cross-compilation, and FROM scratch containers." },
];

fs.mkdirSync(publicDocsDir, { recursive: true });

// 1. Copy individual markdown guides so agents can fetch any single guide directly.
const fullSections = [];
for (const page of PAGES) {
  const srcPath = path.join(docsDir, page.file);
  const content = fs.readFileSync(srcPath, "utf8").trim();
  fs.writeFileSync(path.join(publicDocsDir, page.file), content + "\n", "utf8");
  fullSections.push(content);
}

// 2. Copy the installable Agent Skill so it is also reachable over HTTPS.
const skillSrc = path.resolve(docsDir, "..", "skills", "arc", "SKILL.md");
if (fs.existsSync(skillSrc)) {
  fs.writeFileSync(path.join(publicDir, "SKILL.md"), fs.readFileSync(skillSrc, "utf8"), "utf8");
}

// 3. Generate llms.txt (llmstxt.org format).
const llmsTxt = `# arc

> Fullstack React framework with a Go backend: nested route loaders, streaming deferred data, typed actions, end-to-end TypeScript types, and single-binary deployment with no Node.js or Bun in production.

- Go module: \`github.com/yarlson/arc\` (\`go get github.com/yarlson/arc@v0.2.0\`)
- npm package: \`@yarlson/arc\` (\`npm install @yarlson/arc@^0.2.0\`, includes \`@yarlson/arc/vite\`)
- Repository: https://github.com/yarlson/arc
- Complete single-file docs for LLMs: ${BASE_URL}/llms-full.txt
- Agent Skill (SKILL.md): ${BASE_URL}/SKILL.md

## Docs

${PAGES.map((p) => `- [${p.title}](${BASE_URL}/docs/${p.file}): ${p.summary}`).join("\n")}

## Key Constraints

- Go backend is stdlib-first (\`CGO_ENABLED=0\`, Go 1.27+) and compiles to one static binary with embedded Vite assets.
- No JS runs on the backend: Go renders dynamic \`<head>\` SEO/OpenGraph metadata and embeds \`window.__ARC_INIT__\` inline; React 19 mounts \`#root\` via \`createRoot\` with zero fetch waterfall and zero hydration mismatches.
- Slow fields use \`arc.Defer[T]\` + \`arc.Async(ctx, fn)\` and stream into React 19 \`use()\` inside \`<Suspense>\`.
- Mutations use \`arc.Action\` at \`POST /_arc/action/{name}\` protected by \`http.CrossOriginProtection\`, with \`arc.ActionError\` for user-facing 422 errors.
`;

fs.writeFileSync(path.join(publicDir, "llms.txt"), llmsTxt, "utf8");

// 4. Generate llms-full.txt (all guides concatenated in order).
const llmsFullTxt = `# arc — Complete Documentation

> Source: https://github.com/yarlson/arc · Web: ${BASE_URL}/

${fullSections.join("\n\n---\n\n")}
`;

fs.writeFileSync(path.join(publicDir, "llms-full.txt"), llmsFullTxt, "utf8");
console.log(`Generated llms.txt, llms-full.txt, SKILL.md, and ${PAGES.length} raw docs in docs/web/public/`);
