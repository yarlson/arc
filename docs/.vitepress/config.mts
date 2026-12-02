import minDark from "@shikijs/themes/min-dark";
import { defineConfig, type HeadConfig } from "vitepress";
import { writeAgentFiles } from "./agent-files.ts";
import { base, pages, siteURL } from "./pages.ts";

// The previous docs site addressed each guide as /arc/#<id>; send those links to the guide's own page.
const redirectHashLinks = `(function () {
  var id = location.hash.slice(1), path = location.pathname;
  if (${JSON.stringify(pages.map((page) => page.id))}.indexOf(id) >= 0 && (path === "${base}" || path === "${base}index.html")) {
    location.replace("${base}" + id);
  }
})();`;

// min-dark draws comments in #6b737c, which is 4.0:1 on the code block background; WCAG AA needs 4.5:1.
const codeTheme = { ...minDark, colorReplacements: { "#6b737c": "#8b949e" } };

export default defineConfig({
  title: "arc",
  description: "Build fullstack React apps with a Go backend: nested loaders, streaming data, typed actions, end-to-end TypeScript types, and single-binary deployment.",
  base,
  cleanUrls: true,
  sitemap: { hostname: siteURL },
  markdown: { theme: { light: codeTheme, dark: codeTheme } },
  head: [
    ["link", { rel: "icon", type: "image/svg+xml", href: `${base}brand/arc-icon.svg` }],
    ["meta", { name: "theme-color", content: "#f6f4ef" }],
    ["script", {}, redirectHashLinks],
  ],
  transformHead({ pageData }) {
    const id = pageData.relativePath.replace(/\.md$/, "");
    const head: HeadConfig[] = [["link", { rel: "describedby", href: `${base}llms.txt` }]];
    if (pages.some((page) => page.id === id)) {
      head.push(["link", { rel: "alternate", type: "text/markdown", href: `${base}${id}.md` }]);
    }
    return head;
  },
  themeConfig: {
    logo: { light: "/brand/arc-wordmark.svg", dark: "/brand/arc-wordmark-dark.svg", alt: "arc" },
    siteTitle: false,
    nav: [
      { text: "Guides", link: "/getting-started", activeMatch: "^/(?!$)" },
      {
        text: "For agents",
        items: [
          { text: "llms.txt", link: `${siteURL}llms.txt` },
          { text: "llms-full.txt", link: `${siteURL}llms-full.txt` },
          { text: "SKILL.md", link: `${siteURL}SKILL.md` },
        ],
      },
    ],
    sidebar: [{ text: "Guides", items: pages.map((page) => ({ text: page.title, link: `/${page.id}` })) }],
    search: { provider: "local" },
    editLink: {
      pattern: "https://github.com/yarlson/arc/edit/main/docs/:path",
      text: "Edit this page on GitHub",
    },
    socialLinks: [{ icon: "github", link: "https://github.com/yarlson/arc", ariaLabel: "GitHub" }],
  },
  buildEnd(site) {
    writeAgentFiles(site.srcDir, site.outDir);
  },
});
