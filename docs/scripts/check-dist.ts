// check-dist verifies the built site: every guide has its page, Markdown copies, and agent <link> tags,
// and every link in llms.txt resolves to a built file.
import fs from "node:fs";
import path from "node:path";
import { base, pages, siteURL } from "../.vitepress/pages.ts";

const dist = path.join(import.meta.dir, "..", ".vitepress", "dist");
const problems: string[] = [];

function linkTags(html: string): Record<string, string>[] {
  return [...html.matchAll(/<link\b([^>]*)>/g)].map(([, attrs]) =>
    Object.fromEntries([...attrs.matchAll(/([\w-]+)="([^"]*)"/g)].map(([, name, value]) => [name, value])),
  );
}

function requireFile(file: string, reason: string) {
  if (!fs.existsSync(path.join(dist, file))) problems.push(`${file} is missing (${reason})`);
}

for (const { id } of pages) {
  requireFile(`${id}.md`, `Markdown alternate of /${id}`);
  requireFile(`docs/${id}.md`, "URL linked by earlier llms.txt files");

  const htmlFile = path.join(dist, `${id}.html`);
  if (!fs.existsSync(htmlFile)) {
    problems.push(`${id}.html is missing (guide page)`);
    continue;
  }
  const links = linkTags(fs.readFileSync(htmlFile, "utf8"));
  const wanted = [
    { rel: "alternate", type: "text/markdown", href: `${base}${id}.md` },
    { rel: "describedby", href: `${base}llms.txt` },
  ];
  for (const want of wanted) {
    if (!links.some((link) => Object.entries(want).every(([name, value]) => link[name] === value))) {
      problems.push(`${id}.html has no <link ${Object.entries(want).map(([n, v]) => `${n}="${v}"`).join(" ")}>`);
    }
  }
}

const llmsTxt = fs.readFileSync(path.join(dist, "llms.txt"), "utf8");
if (!llmsTxt.includes(`\nBase URL: ${siteURL}\n`)) problems.push(`llms.txt has no "Base URL: ${siteURL}" line`);
for (const [, target] of llmsTxt.matchAll(/\]\(([^)]+)\)/g)) {
  if (/^https?:/.test(target) && !target.startsWith(siteURL)) continue;
  requireFile(target.startsWith(siteURL) ? target.slice(siteURL.length) : target, "linked from llms.txt");
}

if (problems.length > 0) {
  console.error(`check-dist: ${problems.length} problem(s) in ${dist}:\n- ${problems.join("\n- ")}`);
  process.exit(1);
}
console.log(`check-dist: ${pages.length} guides and llms.txt links OK`);
