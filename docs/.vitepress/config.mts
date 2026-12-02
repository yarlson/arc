import { defineConfig } from "vitepress";
import { writeAgentFiles } from "./agent-files.ts";
import { base, pages, siteURL } from "./pages.ts";

export default defineConfig({
  title: "arc",
  description: "Go-first fullstack framework for React 19 frontends and pure-Go backends.",
  base,
  cleanUrls: true,
  sitemap: { hostname: siteURL },
  themeConfig: {
    nav: [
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
    socialLinks: [{ icon: "github", link: "https://github.com/yarlson/arc" }],
  },
  buildEnd(site) {
    writeAgentFiles(site.srcDir, site.outDir);
  },
});
