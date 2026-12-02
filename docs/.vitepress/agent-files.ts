import fs from "node:fs";
import path from "node:path";
import { pages, siteURL } from "./pages.ts";

// writeAgentFiles writes the llms.txt (v2.1) files, SKILL.md, and a Markdown copy of each guide into outDir.
export function writeAgentFiles(srcDir: string, outDir: string) {
  const repoDir = path.join(srcDir, "..");
  const { version } = JSON.parse(fs.readFileSync(path.join(repoDir, "client", "package.json"), "utf8"));
  const guides = pages.map((page) => ({
    ...page,
    markdown: fs.readFileSync(path.join(srcDir, `${page.id}.md`), "utf8").trim() + "\n",
  }));

  // /<id>.md is the llms.txt v2 Markdown alternate of /<id>; /docs/<id>.md is the URL that earlier llms.txt files linked.
  fs.mkdirSync(path.join(outDir, "docs"), { recursive: true });
  for (const guide of guides) {
    fs.writeFileSync(path.join(outDir, `${guide.id}.md`), guide.markdown);
    fs.writeFileSync(path.join(outDir, "docs", `${guide.id}.md`), guide.markdown);
  }

  fs.copyFileSync(path.join(repoDir, "skills", "arc", "SKILL.md"), path.join(outDir, "SKILL.md"));

  const llmsTxt = `# arc

> Fullstack React framework with a Go backend: nested route loaders, streaming deferred data, typed actions, end-to-end TypeScript types, and single-binary deployment with no Node.js or Bun in production.

Base URL: ${siteURL}

- Go module: \`github.com/yarlson/arc\` (\`go get github.com/yarlson/arc@v${version}\`)
- npm package: \`@yarlson/arc\` (\`npm install @yarlson/arc@^${version}\`, includes \`@yarlson/arc/vite\`)
- Repository: https://github.com/yarlson/arc

### Key constraints

- The Go backend is stdlib-first Go 1.27 with \`CGO_ENABLED=0\`.
- No JavaScript runs on the backend: Go renders dynamic \`<head>\` SEO and OpenGraph metadata and embeds \`window.__ARC_INIT__\` inline; React 19 mounts \`#root\` with \`createRoot\`, with no initial fetch waterfall and no hydration mismatches.
- Slow fields use \`arc.Defer[T]\` with \`arc.Async(ctx, fn)\` and stream into React 19 \`use()\` inside \`<Suspense>\`.
- Mutations use \`arc.Action\` at \`POST /_arc/action/{name}\`, protected by \`http.CrossOriginProtection\`, with \`arc.ActionError\` for user-facing 422 errors.

## Guides

Each guide covers one part of the framework, in reading order.

${guides.map((g) => `- [${g.title}](${g.id}.md): ${g.summary}`).join("\n")}

## Single files

- [All guides in one file](llms-full.txt): every guide above, concatenated in order.
- [Agent Skill](SKILL.md): the installable \`arc\` skill for coding agents.
`;
  fs.writeFileSync(path.join(outDir, "llms.txt"), llmsTxt);

  const llmsFullTxt = `# arc — Complete Documentation

> Source: https://github.com/yarlson/arc · Web: ${siteURL}

${guides.map((g) => g.markdown.trim()).join("\n\n---\n\n")}
`;
  fs.writeFileSync(path.join(outDir, "llms-full.txt"), llmsFullTxt);
}
