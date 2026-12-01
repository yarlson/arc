import React, { useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import "./styles.css";
import { MarkdownView } from "./markdown";

import gettingStartedMd from "../../getting-started.md?raw";
import routingMd from "../../routing-and-loaders.md?raw";
import streamingMd from "../../streaming-defer.md?raw";
import actionsMd from "../../actions-and-csrf.md?raw";
import typegenMd from "../../typegen-and-vite.md?raw";
import devToolsMd from "../../dev-tools.md?raw";
import deploymentMd from "../../deployment.md?raw";

interface DocPage {
  id: string;
  title: string;
  content: string;
}

const PAGES: DocPage[] = [
  { id: "getting-started", title: "Getting Started", content: gettingStartedMd },
  { id: "routing-and-loaders", title: "Routing & Loaders", content: routingMd },
  { id: "streaming-defer", title: "Streaming Defer[T]", content: streamingMd },
  { id: "actions-and-csrf", title: "Actions & CSRF", content: actionsMd },
  { id: "typegen-and-vite", title: "Typegen & Vite", content: typegenMd },
  { id: "dev-tools", title: "Dev Server & Dev Tools", content: devToolsMd },
  { id: "deployment", title: "Deployment", content: deploymentMd },
];

function initialPageID(): string {
  const hash = window.location.hash.replace(/^#/, "");
  return PAGES.some((p) => p.id === hash) ? hash : PAGES[0].id;
}

function DocsApp() {
  const [activeID, setActiveID] = useState<string>(initialPageID);
  const [query, setQuery] = useState("");
  const [dark, setDark] = useState(false);

  useEffect(() => {
    document.documentElement.dataset.theme = dark ? "dark" : "light";
  }, [dark]);

  useEffect(() => {
    const onHash = () => setActiveID(initialPageID());
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return PAGES;
    return PAGES.filter(
      (p) => p.title.toLowerCase().includes(q) || p.content.toLowerCase().includes(q)
    );
  }, [query]);

  const currentIdx = PAGES.findIndex((p) => p.id === activeID);
  const current = PAGES[currentIdx] ?? PAGES[0];
  const prev = currentIdx > 0 ? PAGES[currentIdx - 1] : null;
  const next = currentIdx < PAGES.length - 1 ? PAGES[currentIdx + 1] : null;

  const selectPage = (id: string) => {
    setActiveID(id);
    window.location.hash = id;
    window.scrollTo({ top: 0 });
  };

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="brand">
          <span className="brand-title">arc</span>
          <span className="brand-badge">Go 1.27 · React 19</span>
        </div>
        <input
          className="search-input"
          type="search"
          placeholder="Filter docs..."
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <ul className="nav-list">
          {filtered.map((page) => (
            <li key={page.id}>
              <button
                className={`nav-btn ${page.id === current.id ? "active" : ""}`}
                onClick={() => selectPage(page.id)}
              >
                {page.title}
              </button>
            </li>
          ))}
        </ul>
        <button className="theme-btn" onClick={() => setDark((d) => !d)}>
          Switch to {dark ? "Light" : "Dark"} Mode
        </button>
        <div className="agent-links">
          <span>For Agents (AX)</span>
          <a href="./llms.txt">llms.txt</a>
          <a href="./llms-full.txt">llms-full.txt</a>
          <a href="./SKILL.md">SKILL.md</a>
        </div>
      </aside>
      <main className="content">
        <MarkdownView source={current.content} />
        <nav className="pager">
          <div>
            {prev && (
              <button onClick={() => selectPage(prev.id)}>← {prev.title}</button>
            )}
          </div>
          <div>
            {next && (
              <button onClick={() => selectPage(next.id)}>{next.title} →</button>
            )}
          </div>
        </nav>
      </main>
    </div>
  );
}

createRoot(document.getElementById("root")!).render(<DocsApp />);
