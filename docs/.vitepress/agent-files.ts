import fs from "node:fs";
import path from "node:path";
import { pages, siteURL } from "./pages.ts";

// writeAgentFiles writes llms.txt, llms-full.txt, SKILL.md, and a raw copy of each guide into outDir.
export function writeAgentFiles(srcDir: string, outDir: string) {
  const guides = pages.map((page) => ({
    ...page,
    markdown: fs.readFileSync(path.join(srcDir, `${page.id}.md`), "utf8").trim() + "\n",
  }));

  fs.mkdirSync(path.join(outDir, "docs"), { recursive: true });
  for (const guide of guides) {
    fs.writeFileSync(path.join(outDir, "docs", `${guide.id}.md`), guide.markdown);
  }

  fs.copyFileSync(path.join(srcDir, "..", "skills", "arc", "SKILL.md"), path.join(outDir, "SKILL.md"));

  const llmsTxt = `# arc

> Go-first fullstack framework for React 19 frontends and pure-Go (CGO_ENABLED=0, zero external Go dependencies) backends. Compiles to one static Go binary with zero Node.js, Bun, or embedded JS engine in production.

- Go module: \`github.com/yarlson/arc\` (\`go get github.com/yarlson/arc@v0.1.0\`)
- npm package: \`@yarlson/arc\` (\`npm install @yarlson/arc@^0.1.0\`, includes \`@yarlson/arc/vite\`)
- Repository: https://github.com/yarlson/arc
- Complete single-file docs for LLMs: ${siteURL}llms-full.txt
- Agent Skill (SKILL.md): ${siteURL}SKILL.md

## Docs

${guides.map((g) => `- [${g.title}](${siteURL}docs/${g.id}.md): ${g.summary}`).join("\n")}

## Key Constraints

- Go backend uses Go 1.27 stdlib only (\`CGO_ENABLED=0\`, zero external Go dependencies).
- No JS runs on the backend: Go renders dynamic \`<head>\` SEO/OpenGraph metadata and embeds \`window.__ARC_INIT__\` inline; React 19 mounts \`#root\` via \`createRoot\` with zero fetch waterfall and zero hydration mismatches.
- Slow fields use \`arc.Defer[T]\` + \`arc.Async(ctx, fn)\` and stream into React 19 \`use()\` inside \`<Suspense>\`.
- Mutations use \`arc.Action\` at \`POST /_arc/action/{name}\` protected by \`http.CrossOriginProtection\`, with \`arc.ActionError\` for user-facing 422 errors.
`;
  fs.writeFileSync(path.join(outDir, "llms.txt"), llmsTxt);

  const llmsFullTxt = `# arc — Complete Documentation

> Source: https://github.com/yarlson/arc · Web: ${siteURL}

${guides.map((g) => g.markdown.trim()).join("\n\n---\n\n")}
`;
  fs.writeFileSync(path.join(outDir, "llms-full.txt"), llmsFullTxt);
}
