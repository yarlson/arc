import { Window } from "happy-dom";

const win = new Window({ url: "http://localhost:8080/projects/42/tasks" });
Object.assign(globalThis, {
  window: win,
  document: win.document,
  HTMLElement: win.HTMLElement,
  Node: win.Node,
  Element: win.Element,
  DocumentFragment: win.DocumentFragment,
  Event: win.Event,
  MouseEvent: win.MouseEvent,
  FormData: win.FormData,
  navigator: win.navigator,
  IS_REACT_ACT_ENVIRONMENT: true,
});

import { describe, expect, test } from "bun:test";
import React, { Suspense, use, useState, act } from "react";
import { createRoot } from "react-dom/client";
import {
  ArcProvider,
  Link,
  Outlet,
  defineRoutes,
  useAction,
  useLoaderData,
} from "./index";

function RootLayout() {
  const data = useLoaderData<{ user: string }>();
  const [sidebarOpen, setSidebarOpen] = useState(false);
  return (
    <div>
      <span data-testid="user">{data.user}</span>
      <button data-testid="toggle" onClick={() => setSidebarOpen((v) => !v)}>
        {sidebarOpen ? "open" : "closed"}
      </button>
      <Link data-testid="nav-settings" to="/projects/42/settings">
        Settings
      </Link>
      <Outlet />
    </div>
  );
}

function StatsView({ promise }: { promise: Promise<{ done: number; total: number }> }) {
  const stats = use(promise);
  return (
    <div data-testid="stats">
      {stats.done}/{stats.total}
    </div>
  );
}

function TasksPage() {
  const data = useLoaderData<{ items: string[]; stats: Promise<{ done: number; total: number }> }>();
  const create = useAction<{ title: string }, { id: string }>("tasks.create");
  return (
    <main>
      <ul data-testid="list">
        {data.items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
      <button data-testid="add" onClick={() => void create.submit({ title: "New Task" })}>
        Add
      </button>
      <Suspense fallback={<div data-testid="loading">Loading...</div>}>
        <StatsView promise={data.stats} />
      </Suspense>
    </main>
  );
}

function SettingsPage() {
  const data = useLoaderData<{ region: string }>();
  return <main data-testid="settings">{data.region}</main>;
}

const routes = defineRoutes({
  root: RootLayout,
  tasks: TasksPage,
  settings: SettingsPage,
});

describe("ArcProvider client runtime", () => {
  test("mounts initial payload, resolves streamed defer, preserves layout state on soft nav, and revalidates action", async () => {
    document.body.innerHTML = `<div id="root"></div>`;
    const rootEl = document.getElementById("root")!;
    const calls: { url: string; headers: Record<string, string> }[] = [];

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = (init?.headers ?? {}) as Record<string, string>;
      calls.push({ url, headers });

      if (url === "/_arc/action/tasks.create") {
        const body = [
          JSON.stringify({ kind: "action", ok: true, data: { id: "t-2" } }),
          JSON.stringify({
            kind: "init",
            url: "/projects/42/tasks",
            chain: ["root", "tasks"],
            matches: [
              { id: "root", data: { user: "Yaroslav" } },
              { id: "tasks", data: { items: ["First", "New Task"], stats: { $defer: 1 } } },
            ],
          }),
          JSON.stringify({ kind: "defer", id: 1, ok: true, value: { done: 2, total: 2 } }),
        ].join("\n");
        return new Response(body, { headers: { "Content-Type": "application/x-ndjson" } });
      }

      if (url === "/projects/42/settings") {
        const body = JSON.stringify({
          kind: "init",
          url: "/projects/42/settings",
          chain: ["root", "settings"],
          title: "Settings · Arc",
          matches: [{ id: "settings", data: { region: "eu-central-1" } }],
        });
        return new Response(body, { headers: { "Content-Type": "application/x-ndjson" } });
      }

      return new Response("not found", { status: 404 });
    }) as typeof fetch;

    const initialPayload = {
      url: "/projects/42/tasks",
      chain: ["root", "tasks"],
      matches: [
        { id: "root", data: { user: "Yaroslav" } },
        { id: "tasks", data: { items: ["First"], stats: { $defer: 1 } } },
      ],
    };

    const root = createRoot(rootEl);
    await act(async () => {
      root.render(
        <ArcProvider routes={routes} initialPayload={initialPayload} fetchImpl={mockFetch} />
      );
    });

    expect(rootEl.querySelector('[data-testid="user"]')?.textContent).toBe("Yaroslav");
    expect(rootEl.querySelector('[data-testid="loading"]')?.textContent).toBe("Loading...");

    // Push streamed defer frame
    await act(async () => {
      window.__ARC_PUSH__?.({ kind: "defer", id: 1, ok: true, value: { done: 1, total: 2 } });
    });
    expect(rootEl.querySelector('[data-testid="stats"]')?.textContent).toBe("1/2");

    // Toggle sidebar state in RootLayout
    await act(async () => {
      (rootEl.querySelector('[data-testid="toggle"]') as HTMLElement).click();
    });
    expect(rootEl.querySelector('[data-testid="toggle"]')?.textContent).toBe("open");

    // Submit action -> single-RT revalidation updates tasks & stats while preserving sidebar state
    await act(async () => {
      (rootEl.querySelector('[data-testid="add"]') as HTMLElement).click();
    });
    expect(rootEl.querySelectorAll('[data-testid="list"] li').length).toBe(2);
    expect(rootEl.querySelector('[data-testid="stats"]')?.textContent).toBe("2/2");
    expect(rootEl.querySelector('[data-testid="toggle"]')?.textContent).toBe("open");

    // Soft-navigate to settings -> sends X-Arc-Loaded: root, preserves sidebar state, updates title
    await act(async () => {
      (rootEl.querySelector('[data-testid="nav-settings"]') as HTMLElement).click();
    });
    expect(rootEl.querySelector('[data-testid="settings"]')?.textContent).toBe("eu-central-1");
    expect(rootEl.querySelector('[data-testid="toggle"]')?.textContent).toBe("open");
    expect(document.title).toBe("Settings · Arc");
    expect(calls[calls.length - 1].headers["X-Arc-Loaded"]).toBe("root");

    await act(async () => {
      root.unmount();
    });
  });
});
