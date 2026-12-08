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
  File: win.File,
  Blob: win.Blob,
  navigator: win.navigator,
  IS_REACT_ACT_ENVIRONMENT: true,
});

import { describe, expect, test } from "bun:test";
import React, { Suspense, use, useOptimistic, useState, startTransition, act } from "react";
import { createRoot } from "react-dom/client";
import {
  ArcProvider,
  DeferStore,
  Form,
  Link,
  NavLink,
  Outlet,
  WhenVisible,
  buildHref,
  defineRoutes,
  reviveData,
  useAction,
  useBlocker,
  useFetcher,
  useFormState,
  useHref,
  useLoaderData,
  useNavigation,
  useParams,
  usePendingActions,
  usePoll,
  usePrefetch,
  useQuery,
  useSearchParams,
  useSnapshot,
} from "./index";
import { createTypedHooks } from "./index";
import { useRouterInternals } from "./router";
import { devTrace } from "./devtrace";
import "./devtools";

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

  test("handles non-NDJSON 403/500 action errors and submits Form as urlencoded", async () => {
    document.body.innerHTML = `<div id="root"></div>`;
    const rootEl = document.getElementById("root")!;
    let lastContentType = "";
    let lastBody = "";
    let actionErrorText = "";

    function FormPage() {
      const failAct = useAction("err.forbidden");
      return (
        <div>
          <button
            data-testid="fail-btn"
            onClick={async () => {
              const res = await failAct.submit({});
              actionErrorText = res.error ?? "";
            }}
          >
            Fail
          </button>
          <Form action="tasks.form" data-testid="form">
            <input name="count" defaultValue="5" />
            <input name="done" type="checkbox" defaultChecked />
            <button type="submit">Submit</button>
          </Form>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = (init?.headers ?? {}) as Record<string, string>;
      lastContentType = headers["Content-Type"] ?? "";
      lastBody = String(init?.body ?? "");

      if (url === "/_arc/action/err.forbidden") {
        return new Response("cross-origin request rejected", {
          status: 403,
          headers: { "Content-Type": "text/plain" },
        });
      }
      return new Response(JSON.stringify({ kind: "action", ok: true }), {
        headers: { "Content-Type": "application/x-ndjson" },
      });
    }) as typeof fetch;

    const root = createRoot(rootEl);
    await act(async () => {
      root.render(
        <ArcProvider
          routes={defineRoutes({ form: FormPage })}
          initialPayload={{ url: "/f", chain: ["form"], matches: [{ id: "form", data: {} }] }}
          fetchImpl={mockFetch}
        />
      );
    });

    await act(async () => {
      (rootEl.querySelector('[data-testid="fail-btn"]') as HTMLElement).click();
    });
    expect(actionErrorText).toBe("cross-origin request rejected");

    await act(async () => {
      const formEl = rootEl.querySelector('[data-testid="form"]') as HTMLFormElement;
      formEl.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(lastContentType).toContain("application/x-www-form-urlencoded");
    expect(lastBody).toContain("count=5");
    expect(lastBody).toContain("done=on");

    await act(async () => {
      root.unmount();
    });
  });
});

async function mount(element: React.ReactElement) {
  document.body.innerHTML = `<div id="root"></div>`;
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  await act(async () => {
    root.render(element);
  });
  return {
    rootEl,
    text: (testID: string) => rootEl.querySelector(`[data-testid="${testID}"]`)?.textContent,
    click: async (testID: string) => {
      await act(async () => {
        (rootEl.querySelector(`[data-testid="${testID}"]`) as HTMLElement).click();
      });
    },
    unmount: () => act(async () => root.unmount()),
  };
}

function ndjson(...frames: unknown[]): Response {
  return new Response(frames.map((f) => JSON.stringify(f)).join("\n"), {
    headers: { "Content-Type": "application/x-ndjson" },
  });
}

/** Waits for the lazily loaded dev tools to render a node, for up to 50 event loop turns. */
async function waitForDevTools(selector: string): Promise<Element | null> {
  for (let i = 0; i < 50; i++) {
    const found = document.querySelector("arc-devtools")?.shadowRoot?.querySelector(selector);
    if (found) return found;
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
  return null;
}

describe("router developer experience", () => {
  test("useLoaderData(routeID) returns that route's data from a nested component", async () => {
    function Root() {
      return <Outlet />;
    }
    function Page() {
      const own = useLoaderData<{ page: string }>();
      const root = useLoaderData<{ user: string }>("root");
      return <span data-testid="out">{`${own.page} by ${root.user}`}</span>;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: Root, page: Page })}
        initialPayload={{
          url: "/p",
          chain: ["root", "page"],
          matches: [
            { id: "root", data: { user: "Ada" } },
            { id: "page", data: { page: "Report" } },
          ],
        }}
      />
    );
    expect(app.text("out")).toBe("Report by Ada");
    await app.unmount();
  });

  test("useLoaderData throws for a route outside the active chain", async () => {
    let caught = "";
    function Page() {
      try {
        useLoaderData("settings");
      } catch (err) {
        caught = (err as Error).message;
      }
      return null;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }] }}
      />
    );
    expect(caught).toBe('useLoaderData("settings"): route is not in the active chain [page]');
    await app.unmount();
  });

  test("a route without a component fails with a message naming the route", async () => {
    const original = console.error;
    console.error = () => {};
    let caught = "";
    class Catch extends React.Component<{ children: React.ReactNode }, { failed: boolean }> {
      state = { failed: false };
      static getDerivedStateFromError() {
        return { failed: true };
      }
      componentDidCatch(err: Error) {
        caught = err.message;
      }
      render() {
        return this.state.failed ? null : this.props.children;
      }
    }
    const app = await mount(
      <Catch>
        <ArcProvider
          routes={defineRoutes({ root: () => <Outlet /> })}
          initialPayload={{
            url: "/x",
            chain: ["root", "missing"],
            matches: [{ id: "root", data: {} }, { id: "missing", data: {} }],
          }}
        />
      </Catch>
    );
    console.error = original;
    expect(caught).toBe(
      'arc: route "missing" has no component. Add it to defineRoutes({ ... }) in your client entry.'
    );
    await app.unmount();
  });

  test("a failed soft navigation is reported through useNavigation().error", async () => {
    function Page() {
      const { error } = useNavigation();
      return (
        <div>
          <Link data-testid="go" to="/broken">Go</Link>
          <span data-testid="error">{error ? `${error.status} ${error.message}` : "none"}</span>
        </div>
      );
    }
    const mockFetch = (async () =>
      new Response("loader error", { status: 500, headers: { "Content-Type": "text/plain" } })) as unknown as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("go");
    expect(app.text("error")).toBe("500 loader error");
    await app.unmount();
  });

  test("revalidate reloads every loader for the current URL and keeps component state", async () => {
    const calls: { url: string; headers: Record<string, string> }[] = [];
    function Root() {
      const data = useLoaderData<{ version: number }>();
      const { revalidate } = useNavigation();
      const [clicks, setClicks] = useState(0);
      return (
        <div>
          <span data-testid="version">{data.version}</span>
          <button data-testid="count" onClick={() => setClicks((n) => n + 1)}>{clicks}</button>
          <button data-testid="revalidate" onClick={() => void revalidate()}>Revalidate</button>
          <Outlet />
        </div>
      );
    }
    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), headers: (init?.headers ?? {}) as Record<string, string> });
      return ndjson({
        kind: "init",
        url: "/p/7",
        chain: ["root", "page"],
        params: { id: "7" },
        matches: [
          { id: "root", data: { version: 2 } },
          { id: "page", data: {} },
        ],
      });
    }) as typeof fetch;
    function Page() {
      return <span data-testid="param">{useParams().id}</span>;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: Root, page: Page })}
        initialPayload={{
          url: "/p/7",
          chain: ["root", "page"],
          params: { id: "7" },
          matches: [
            { id: "root", data: { version: 1 } },
            { id: "page", data: {} },
          ],
        }}
        fetchImpl={mockFetch}
      />
    );
    expect(app.text("param")).toBe("7");
    await app.click("count");
    await app.click("revalidate");

    expect(calls.length).toBe(1);
    expect(calls[0].url).toBe("/p/7");
    expect(calls[0].headers["X-Arc-Loaded"]).toBeUndefined();
    expect(app.text("version")).toBe("2");
    expect(app.text("count")).toBe("1");
    await app.unmount();
  });

  test("in dev mode a server error frame opens the error overlay", async () => {
    function Page() {
      return <Link data-testid="go" to="/boom">Go</Link>;
    }
    const mockFetch = (async (input: RequestInfo | URL) => {
      if (String(input) === "/_arc/dev/manifest") {
        return new Response(JSON.stringify({ routes: [], actions: [] }), {
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(
        JSON.stringify({
          kind: "error",
          error: { message: "panic: nil map", route: "boom", source: "/app/main.go:42", stack: "goroutine 7" },
        }),
        { status: 500, headers: { "Content-Type": "application/x-ndjson" } }
      );
    }) as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{
          url: "/p",
          chain: ["page"],
          matches: [{ id: "page", data: {} }],
          dev: { timingMs: { page: 1 }, viteOrigin: "http://localhost:5173" },
        }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("go");
    await waitForDevTools(".overlay h1");

    const shadow = document.querySelector("arc-devtools")?.shadowRoot;
    const heading = shadow?.querySelector(".overlay h1")?.textContent;
    expect(heading).toBe("panic: nil map");
    expect(shadow?.querySelector(".overlay pre")?.textContent).toBe("goroutine 7");
    await app.unmount();
  });
});

const devInfo = () => ({ timingMs: {}, viteOrigin: "http://localhost:5173" });

const manifestResponse = () =>
  new Response(JSON.stringify({ routes: [], actions: [] }), {
    headers: { "Content-Type": "application/json" },
  });

async function flush() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

describe("review fixes", () => {
  test("typed useParams throws for a route outside the active chain", async () => {
    const { useParams: useTypedParams } = createTypedHooks<
      { home: object; tasks: object },
      Record<string, never>,
      { home: Record<string, never>; tasks: { id: string } }
    >();
    let caught = "";
    function Home() {
      try {
        useTypedParams("tasks");
      } catch (err) {
        caught = (err as Error).message;
      }
      return null;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ home: Home })}
        initialPayload={{ url: "/", chain: ["home"], matches: [{ id: "home", data: {} }] }}
      />
    );
    expect(caught).toBe('useParams("tasks"): route is not in the active chain [home]');
    await app.unmount();
  });

  test("a link with a fragment fetches the path and keeps the fragment in the address", async () => {
    window.history.replaceState(null, "", "/a");
    const fetched: string[] = [];
    function Page() {
      return (
        <div>
          <Link data-testid="other" to="/b#comments">Other</Link>
          <Link data-testid="same" to="/a#top">Same</Link>
        </div>
      );
    }
    const mockFetch = (async (input: RequestInfo | URL) => {
      fetched.push(String(input));
      return ndjson({ kind: "init", url: "/b", chain: ["page"], matches: [{ id: "page", data: {} }] });
    }) as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/a", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );

    const same = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
    await act(async () => {
      app.rootEl.querySelector('[data-testid="same"]')!.dispatchEvent(same);
    });
    expect(same.defaultPrevented).toBe(false);
    expect(fetched).toEqual([]);

    await app.click("other");
    expect(fetched).toEqual(["/b"]);
    expect(window.location.pathname + window.location.hash).toBe("/b#comments");
    await app.unmount();
  });

  test("revalidate keeps the history entry, its state, and the fragment", async () => {
    window.history.replaceState({ scroll: 120 }, "", "/r#section");
    function Page() {
      const { revalidate } = useNavigation();
      return <button data-testid="revalidate" onClick={() => void revalidate()}>R</button>;
    }
    const mockFetch = (async () =>
      ndjson({ kind: "init", url: "/r", chain: ["page"], matches: [{ id: "page", data: {} }] })) as unknown as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/r", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("revalidate");
    expect(window.history.state).toEqual({ scroll: 120 });
    expect(window.location.hash).toBe("#section");
    await app.unmount();
  });

  test("in dev mode a failed Defer value with details opens the overlay", async () => {
    function Page() {
      return null;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/d", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={(async () => manifestResponse()) as unknown as typeof fetch}
      />
    );
    await act(async () => {
      window.__ARC_PUSH__?.({
        kind: "defer",
        id: 1,
        ok: false,
        error: "panic: nil map",
        dev: { message: "panic: nil map", source: "/app/main.go:9", stack: "goroutine 3" },
      });
    });
    await waitForDevTools(".overlay h1");
    const shadow = document.querySelector("arc-devtools")?.shadowRoot;
    expect(shadow?.querySelector(".overlay h1")?.textContent).toBe("panic: nil map");
    expect(shadow?.querySelector(".overlay pre")?.textContent).toBe("goroutine 3");
    await app.unmount();
  });

  test("an aborted navigation is recorded as aborted, not pending", async () => {
    devTrace.clear();
    let release!: () => void;
    const slow = new Promise<void>((resolve) => (release = resolve));
    function Page() {
      return (
        <div>
          <Link data-testid="slow" to="/slow">Slow</Link>
          <Link data-testid="fast" to="/fast">Fast</Link>
        </div>
      );
    }
    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/_arc/dev/manifest") return manifestResponse();
      if (url === "/slow") {
        await slow;
        if (init?.signal?.aborted) throw Object.assign(new Error("aborted"), { name: "AbortError" });
      }
      return ndjson({ kind: "init", url, chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() });
    }) as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/a", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={mockFetch}
      />
    );
    await act(async () => {
      (app.rootEl.querySelector('[data-testid="slow"]') as HTMLElement).click();
    });
    await app.click("fast");
    await act(async () => {
      release();
    });
    await flush();

    const slowReq = devTrace.list().find((r) => r.target === "/slow");
    expect(slowReq?.error).toBe("aborted");
    expect(slowReq?.end).toBeDefined();
    await app.unmount();
  });

  test("the head tab keeps metadata of a layout that soft navigation did not reload", async () => {
    function Root() {
      return (
        <div>
          <Link data-testid="next" to="/b">B</Link>
          <Outlet />
        </div>
      );
    }
    const mockFetch = (async (input: RequestInfo | URL) => {
      if (String(input) === "/_arc/dev/manifest") return manifestResponse();
      return ndjson({
        kind: "init",
        url: "/b",
        chain: ["root", "b"],
        matches: [{ id: "b", data: {} }],
        heads: { b: { title: "B" } },
        dev: devInfo(),
      });
    }) as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: Root, a: () => null, b: () => null })}
        initialPayload={{
          url: "/a",
          chain: ["root", "a"],
          matches: [
            { id: "root", data: {} },
            { id: "a", data: {} },
          ],
          heads: { root: { title: "Site", description: "From the layout" }, a: { title: "A" } },
          dev: devInfo(),
        }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("next");
    await waitForDevTools(".toggle");

    const shadow = document.querySelector("arc-devtools")!.shadowRoot!;
    await act(async () => {
      (shadow.querySelector(".toggle") as HTMLElement).click();
    });
    await act(async () => {
      [...shadow.querySelectorAll(".tabs button")].find((b) => b.textContent === "head")!.dispatchEvent(
        new MouseEvent("click", { bubbles: true })
      );
    });
    const text = shadow.querySelector(".body")?.textContent ?? "";
    expect(text).toContain("titleB");
    expect(text).toContain("descriptionFrom the layout");
    await app.unmount();
  });
});

async function openDevToolsTab(tab: string) {
  const shadow = (await waitForDevTools(".toggle"))!.getRootNode() as ShadowRoot;
  await act(async () => {
    (shadow.querySelector(".toggle") as HTMLElement).click();
  });
  await act(async () => {
    [...shadow.querySelectorAll(".tabs button")].find((b) => b.textContent === tab)!.dispatchEvent(
      new MouseEvent("click", { bubbles: true })
    );
  });
  return shadow;
}

describe("closed plan gaps", () => {
  test("soft navigation updates head tags and keeps fields from the reused layout", async () => {
    document.head.innerHTML = `<title>A · Site</title><meta name="description" content="Page A">`;
    function Root() {
      return (
        <div>
          <Link data-testid="next" to="/b">B</Link>
          <Outlet />
        </div>
      );
    }
    const mockFetch = (async () =>
      ndjson({
        kind: "init",
        url: "/b",
        chain: ["root", "b"],
        matches: [{ id: "b", data: {} }],
        heads: { b: { ogImage: "https://example.com/b.png" } },
      })) as unknown as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: Root, a: () => null, b: () => null })}
        initialPayload={{
          url: "/a",
          chain: ["root", "a"],
          matches: [
            { id: "root", data: {} },
            { id: "a", data: {} },
          ],
          heads: { root: { title: "Site" }, a: { title: "A · Site", description: "Page A" } },
        }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("next");

    expect(document.title).toBe("Site");
    expect(document.head.querySelector('meta[name="description"]')).toBeNull();
    expect(document.head.querySelector('meta[property="og:image"]')?.getAttribute("content")).toBe(
      "https://example.com/b.png"
    );
    await app.unmount();
  });

  test("the reject control turns resolved Defer values into errors", async () => {
    function Stats({ promise }: { promise: Promise<number> }) {
      return <span data-testid="stats">{use(promise)}</span>;
    }
    function Page() {
      const data = useLoaderData<{ count?: Promise<number> }>();
      return (
        <div>
          <Link data-testid="next" to="/next">Next</Link>
          {data.count && (
            <Suspense fallback={<span data-testid="stats">loading</span>}>
              <Stats promise={data.count} />
            </Suspense>
          )}
        </div>
      );
    }
    const mockFetch = (async (input: RequestInfo | URL) => {
      if (String(input) === "/_arc/dev/manifest") return manifestResponse();
      return ndjson(
        { kind: "init", url: "/next", chain: ["page"], matches: [{ id: "page", data: { count: { $defer: 1 } } }], dev: devInfo() },
        { kind: "defer", id: 1, ok: true, value: 3 }
      );
    }) as typeof fetch;
    const original = console.error;
    console.error = () => {};
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={mockFetch}
      />
    );
    const shadow = await openDevToolsTab("network");
    const reject = shadow.querySelector('input[type="checkbox"]') as HTMLInputElement;
    await act(async () => {
      reject.click();
    });

    await app.click("next");
    const heading = await waitForDevTools(".overlay h1");
    console.error = original;
    expect(heading?.textContent).toBe("rejected by arc dev tools");

    await act(async () => {
      reject.click();
    });
    await app.unmount();
  });

  test("the actions playground starts with the input type's zero value", async () => {
    const manifest = {
      routes: [],
      actions: [{ name: "tasks.create", input: "main.CreateTaskInput", output: "main.Out", inputExample: { title: "" } }],
    };
    const mockFetch = (async () =>
      new Response(JSON.stringify(manifest), { headers: { "Content-Type": "application/json" } })) as unknown as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: () => null })}
        initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={mockFetch}
      />
    );
    const shadow = await openDevToolsTab("actions");
    let textarea: HTMLTextAreaElement | null = null;
    for (let i = 0; i < 50 && !textarea; i++) {
      textarea = shadow.querySelector("textarea");
      if (!textarea) await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
    }
    expect(textarea?.value).toBe('{\n  "title": ""\n}');
    await app.unmount();
  });

  test("the overlay shows the source lines around the panic", async () => {
    function Page() {
      return <Link data-testid="go" to="/boom">Go</Link>;
    }
    const mockFetch = (async (input: RequestInfo | URL) => {
      if (String(input) === "/_arc/dev/manifest") return manifestResponse();
      return new Response(
        JSON.stringify({
          kind: "error",
          error: {
            message: "panic: nil map",
            location: "/app/main.go:42",
            snippet: { file: "/app/main.go", line: 42, first: 41, lines: ["a := m", "m[k] = 1", "return a"] },
          },
        }),
        { status: 500, headers: { "Content-Type": "application/x-ndjson" } }
      );
    }) as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("go");
    const highlighted = await waitForDevTools(".overlay .snippet .hl");
    expect(highlighted?.textContent).toBe("42m[k] = 1");
    await app.unmount();
  });
});

describe("review findings", () => {
  test("Back then Forward while the Back request is pending keeps the current page", async () => {
    let releaseA!: () => void;
    const aPending = new Promise<void>((resolve) => (releaseA = resolve));
    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      await aPending;
      if (init?.signal?.aborted) throw Object.assign(new Error("aborted"), { name: "AbortError" });
      return ndjson({ kind: "init", url: String(input), chain: ["a"], matches: [{ id: "a", data: {} }] });
    }) as typeof fetch;
    window.history.replaceState(null, "", "/b");
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ a: () => <span data-testid="page">A</span>, b: () => <span data-testid="page">B</span> })}
        initialPayload={{ url: "/b", chain: ["b"], matches: [{ id: "b", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );

    await act(async () => {
      window.history.replaceState(null, "", "/a");
      window.dispatchEvent(new win.PopStateEvent("popstate") as unknown as Event);
    });
    await act(async () => {
      window.history.replaceState(null, "", "/b");
      window.dispatchEvent(new win.PopStateEvent("popstate") as unknown as Event);
    });
    await act(async () => {
      releaseA();
    });
    await flush();

    expect(app.text("page")).toBe("B");
    expect(window.location.pathname).toBe("/b");
    await app.unmount();
  });

  test("a fragment with a literal percent sign keeps the destination mounted", async () => {
    const mockFetch = (async () =>
      ndjson({ kind: "init", url: "/b", chain: ["b"], matches: [{ id: "b", data: {} }] })) as unknown as typeof fetch;
    function A() {
      return <Link data-testid="go" to="/b#100%">B</Link>;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ a: A, b: () => <span data-testid="page">B</span> })}
        initialPayload={{ url: "/a", chain: ["a"], matches: [{ id: "a", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("go");
    expect(app.text("page")).toBe("B");
    await app.unmount();
  });

  test("a Defer value read with use() shows its Go stack in the overlay", async () => {
    function Value({ promise }: { promise: Promise<number> }) {
      return <span>{use(promise)}</span>;
    }
    function Page() {
      const data = useLoaderData<{ count: Promise<number> }>();
      return (
        <Suspense fallback={<span>loading</span>}>
          <Value promise={data.count} />
        </Suspense>
      );
    }
    const original = console.error;
    console.error = () => {};
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/d", chain: ["page"], matches: [{ id: "page", data: { count: { $defer: 1 } } }], dev: devInfo() }}
        fetchImpl={(async () => manifestResponse()) as unknown as typeof fetch}
      />
    );
    await act(async () => {
      window.__ARC_PUSH__?.({
        kind: "defer",
        id: 1,
        ok: false,
        error: "panic: nil map",
        dev: { message: "panic: nil map", source: "/app/main.go:9", stack: "goroutine 3" },
      });
    });
    await waitForDevTools(".overlay pre");
    await flush();
    console.error = original;
    const shadow = document.querySelector("arc-devtools")!.shadowRoot!;
    expect(shadow.querySelector(".overlay h1")?.textContent).toBe("panic: nil map");
    expect(shadow.querySelector(".overlay pre")?.textContent).toBe("goroutine 3");
    await app.unmount();
  });

  test("soft navigation to an untitled page clears the previous title", async () => {
    document.title = "A";
    const mockFetch = (async () =>
      ndjson({ kind: "init", url: "/b", chain: ["b"], matches: [{ id: "b", data: {} }], heads: {} })) as unknown as typeof fetch;
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ a: () => <Link data-testid="go" to="/b">B</Link>, b: () => null })}
        initialPayload={{ url: "/a", chain: ["a"], matches: [{ id: "a", data: {} }], heads: { a: { title: "A" } } }}
        fetchImpl={mockFetch}
      />
    );
    await app.click("go");
    expect(document.title).toBe("");
    await app.unmount();
  });

  test("the router reloads loader data after an arc dev rebuild, with or without the panel", async () => {
    class FakeEventSource {
      static CLOSED = 2;
      static last: FakeEventSource | null = null;
      readyState = 1;
      onmessage: ((e: { data: string }) => void) | null = null;
      onerror: (() => void) | null = null;
      constructor(readonly url: string) {
        FakeEventSource.last = this;
      }
      close() {
        this.readyState = 2;
      }
      emit(msg: object) {
        this.onmessage?.({ data: JSON.stringify(msg) });
      }
    }
    Object.assign(globalThis, { EventSource: FakeEventSource });
    let version = 1;
    const mockFetch = (async (input: RequestInfo | URL) => {
      if (String(input) === "/_arc/dev/manifest") return manifestResponse();
      version++;
      return ndjson({
        kind: "init",
        url: "/r",
        chain: ["page"],
        matches: [{ id: "page", data: { version } }],
        dev: { ...devInfo(), generation: String(version) },
      });
    }) as typeof fetch;
    function Page() {
      return <span data-testid="version">{useLoaderData<{ version: number }>().version}</span>;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/r", chain: ["page"], matches: [{ id: "page", data: { version: 1 } }], dev: { ...devInfo(), generation: "1" } }}
        fetchImpl={mockFetch}
      />
    );
    const events = FakeEventSource.last!;
    expect(events.url).toBe("/_arc/dev/events");

    await act(async () => events.emit({ type: "hello", generation: "1" }));
    expect(app.text("version")).toBe("1");

    await act(async () => events.emit({ type: "reload" }));
    await flush();
    expect(app.text("version")).toBe("2");

    await act(async () => events.emit({ type: "hello", generation: "5" }));
    await flush();
    expect(app.text("version")).toBe("3");

    delete (globalThis as { EventSource?: unknown }).EventSource;
    await app.unmount();
  });
});

describe("route error boundaries and status errors", () => {
  test("renders route error component on 404 soft nav while preserving parent layout and history", async () => {
    window.history.replaceState(null, "", "/posts/1");
    function Root() {
      const data = useLoaderData<{ user: string }>();
      const [open, setOpen] = useState(false);
      return (
        <div>
          <span data-testid="user">{data.user}</span>
          <button data-testid="toggle" onClick={() => setOpen((v) => !v)}>
            {open ? "open" : "closed"}
          </button>
          <Link data-testid="missing" to="/posts/999">Missing</Link>
          <Link data-testid="ok" to="/posts/2">Post 2</Link>
          <Outlet />
        </div>
      );
    }
    function Post() {
      const data = useLoaderData<{ title: string }>();
      return <h1 data-testid="post">{data.title}</h1>;
    }
    function PostError({ error }: { error: { status?: number; message: string }; reset: () => void }) {
      return <div data-testid="post-err">{`${error.status}: ${error.message}`}</div>;
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/posts/999") {
        return new Response(
          JSON.stringify({
            kind: "error",
            url: "/posts/999",
            chain: ["root", "post"],
            matches: [],
            error: { status: 404, message: "post not found", route: "post" },
          }),
          { status: 404, headers: { "Content-Type": "application/x-ndjson" } }
        );
      }
      return ndjson({
        kind: "init",
        url: "/posts/2",
        chain: ["root", "post"],
        matches: [{ id: "post", data: { title: "Second Post" } }],
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          root: Root,
          post: { component: Post, error: PostError },
        })}
        initialPayload={{
          url: "/posts/1",
          chain: ["root", "post"],
          matches: [
            { id: "root", data: { user: "Ada" } },
            { id: "post", data: { title: "First Post" } },
          ],
        }}
        fetchImpl={mockFetch}
      />
    );

    await app.click("toggle");
    expect(app.text("toggle")).toBe("open");

    // Soft nav to 404 keeps root layout mounted & stateful and updates URL history
    await app.click("missing");
    expect(app.text("user")).toBe("Ada");
    expect(app.text("toggle")).toBe("open");
    expect(app.text("post-err")).toBe("404: post not found");
    expect(window.location.pathname).toBe("/posts/999");

    // Navigating to a valid route clears the error boundary automatically
    await app.click("ok");
    expect(app.text("post")).toBe("Second Post");
    expect(app.text("post-err")).toBeUndefined();
    await app.unmount();
  });

  test("bubbles server and render errors to nearest ancestor error boundary, resets on navigation and reset(), and catches rejected Defer", async () => {
    const original = console.error;
    console.error = () => {};
    try {
      let revalCount = 0;
      let shouldCrash = true;

      function Root() {
        return (
          <div>
            <Link data-testid="safe" to="/safe">Safe</Link>
            <Outlet />
          </div>
        );
      }
      function RootError({ error, reset }: { error: { status?: number; message: string }; reset: () => void }) {
        return (
          <div>
            <span data-testid="root-err">{`${error.status ?? "render"}: ${error.message}`}</span>
            <button data-testid="retry" onClick={reset}>Retry</button>
          </div>
        );
      }
      function CrashPage(): React.ReactElement {
        if (shouldCrash) throw new Error("boom in render");
        return <span data-testid="recovered">recovered</span>;
      }
      function DeferConsumer({ promise }: { promise: Promise<string> }) {
        return <span>{use(promise)}</span>;
      }
      function DeferPage() {
        const data = useLoaderData<{ val: Promise<string> }>();
        return (
          <Suspense fallback={<span>loading</span>}>
            <DeferConsumer promise={data.val} />
          </Suspense>
        );
      }

      const mockFetch = (async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url === "/safe") {
          return ndjson({
            kind: "init",
            url: "/safe",
            chain: ["root", "safe"],
            matches: [
              { id: "root", data: {} },
              { id: "safe", data: {} },
            ],
          });
        }
        revalCount++;
        shouldCrash = false;
        return ndjson({
          kind: "init",
          url: "/crash",
          chain: ["root", "crash"],
          matches: [
            { id: "root", data: {} },
            { id: "crash", data: {} },
          ],
        });
      }) as typeof fetch;

      // 1. Server error on leaf without its own error component bubbles to root's error component
      const app1 = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: { component: Root, error: RootError },
            post: () => <span data-testid="post">ok</span>,
          })}
          initialPayload={{
            url: "/posts/403",
            chain: ["root", "post"],
            matches: [{ id: "root", data: {} }],
            error: { status: 403, message: "forbidden", route: "post" },
          }}
          fetchImpl={mockFetch}
        />
      );
      expect(app1.text("root-err")).toBe("403: forbidden");
      await app1.unmount();

      // 2. Render error in leaf bubbles to root's error component; reset() revalidates cleanly
      const app2 = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: { component: Root, error: RootError },
            crash: CrashPage,
            safe: () => <span data-testid="safe-page">ok</span>,
          })}
          initialPayload={{
            url: "/crash",
            chain: ["root", "crash"],
            matches: [{ id: "root", data: {} }, { id: "crash", data: {} }],
          }}
          fetchImpl={mockFetch}
        />
      );
      expect(app2.text("root-err")).toBe("render: boom in render");
      await app2.click("retry");
      expect(revalCount).toBe(1);
      expect(app2.text("recovered")).toBe("recovered");
      await app2.unmount();

      // 3. Leaf render error resets on navigation from parent layout & rejected Defer caught by DefaultErrorFallback
      shouldCrash = true;
      const app3 = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: Root,
            crash: CrashPage,
            safe: () => <span data-testid="safe-page">safe</span>,
            defer: DeferPage,
          })}
          initialPayload={{
            url: "/crash",
            chain: ["root", "crash"],
            matches: [{ id: "root", data: {} }, { id: "crash", data: {} }],
          }}
          fetchImpl={mockFetch}
        />
      );
      expect(app3.rootEl.querySelector("[data-arc-error-boundary]")?.textContent).toContain("boom in render");
      await app3.click("safe");
      expect(app3.text("safe-page")).toBe("safe");
      await app3.unmount();

      const app4 = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: () => <Outlet />,
            defer: DeferPage,
          })}
          initialPayload={{
            url: "/defer",
            chain: ["root", "defer"],
            matches: [
              { id: "root", data: {} },
              { id: "defer", data: { val: { $defer: 1 } } },
            ],
          }}
        />
      );
      await act(async () => {
        window.__ARC_PUSH__?.({ kind: "defer", id: 1, ok: false, error: "deferred load failed" });
      });
      await flush();
      expect(app4.rootEl.querySelector("[data-arc-error-boundary]")?.textContent).toContain("deferred load failed");
      await app4.unmount();
    } finally {
      console.error = original;
    }
  });

  test("uses ArcProvider errorFallback for leaf errors while keeping parent layout mounted", async () => {
    function Root() {
      return (
        <div>
          <span data-testid="shell">shell</span>
          <Outlet />
        </div>
      );
    }
    function AppFallback({ error }: { error: { status?: number; message: string }; reset: () => void }) {
      return <div data-testid="fallback">{`${error.status}:${error.message}`}</div>;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: Root, post: () => null })}
        errorFallback={AppFallback}
        initialPayload={{
          url: "/posts/404",
          chain: ["root", "post"],
          matches: [{ id: "root", data: {} }],
          error: { status: 404, message: "gone", route: "post" },
        }}
      />
    );
    expect(app.text("shell")).toBe("shell");
    expect(app.text("fallback")).toBe("404:gone");
    await app.unmount();
  });

  test("404 status error in dev mode renders route error boundary without blocking crash overlay", async () => {
    function PostError({ error }: { error: { status?: number; message: string }; reset: () => void }) {
      return <div data-testid="not-found">{error.message}</div>;
    }
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          root: () => <Outlet />,
          post: { component: () => null, error: PostError },
        })}
        initialPayload={{
          url: "/posts/missing",
          chain: ["root", "post"],
          matches: [{ id: "root", data: {} }],
          error: { status: 404, message: "missing post", route: "post" },
          dev: devInfo(),
        }}
        fetchImpl={(async () => manifestResponse()) as unknown as typeof fetch}
      />
    );
    await waitForDevTools(".toggle");
    expect(app.text("not-found")).toBe("missing post");
    const shadow = document.querySelector("arc-devtools")?.shadowRoot;
    expect(shadow?.querySelector(".overlay")).toBeNull();
    await app.unmount();
  });

  test("dev overlay dismiss keeps route error boundary mounted and failed Defer respects local ErrorBoundary", async () => {
    const original = console.error;
    console.error = () => {};
    try {
      // 1. Dismissing 500 dev overlay keeps route error boundary mounted
      function PostError({ error }: { error: { status?: number; message: string }; reset: () => void }) {
        return <div data-testid="post-err">{error.message}</div>;
      }
      const app1 = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: () => <Outlet />,
            post: { component: () => <span data-testid="post-ok">ok</span>, error: PostError },
          })}
          initialPayload={{
            url: "/posts/broken",
            chain: ["root", "post"],
            matches: [{ id: "root", data: {} }],
            error: { status: 500, message: "boom", route: "post", stack: "goroutine 1" },
            dev: devInfo(),
          }}
          fetchImpl={(async () => manifestResponse()) as unknown as typeof fetch}
        />
      );
      await waitForDevTools(".overlay");
      const shadow = document.querySelector("arc-devtools")!.shadowRoot!;
      await act(async () => {
        (shadow.querySelector(".overlay") as HTMLElement).click();
      });
      expect(shadow.querySelector(".overlay")).toBeNull();
      expect(app1.text("post-err")).toBe("boom");
      expect(app1.text("post-ok")).toBeUndefined();
      await app1.unmount();

      // 2. Failed Defer in dev mode with frame.dev.route does NOT unmount route or bypass local boundary
      class LocalBoundary extends React.Component<
        { children: React.ReactNode },
        { err: string | null }
      > {
        state = { err: null as string | null };
        static getDerivedStateFromError(e: Error) {
          return { err: e.message };
        }
        render() {
          return this.state.err ? <span data-testid="local-err">{this.state.err}</span> : this.props.children;
        }
      }
      function Widget({ promise }: { promise: Promise<string> }) {
        return <span>{use(promise)}</span>;
      }
      function Page() {
        const data = useLoaderData<{ w: Promise<string> }>();
        return (
          <div>
            <span data-testid="page-alive">alive</span>
            <LocalBoundary>
              <Suspense fallback={<span>loading</span>}>
                <Widget promise={data.w} />
              </Suspense>
            </LocalBoundary>
          </div>
        );
      }
      const app2 = await mount(
        <ArcProvider
          routes={defineRoutes({ page: Page })}
          initialPayload={{
            url: "/w",
            chain: ["page"],
            matches: [{ id: "page", data: { w: { $defer: 1 } } }],
            dev: devInfo(),
          }}
          fetchImpl={(async () => manifestResponse()) as unknown as typeof fetch}
        />
      );
      await act(async () => {
        window.__ARC_PUSH__?.({
          kind: "defer",
          id: 1,
          ok: false,
          error: "widget failed",
          dev: { message: "widget failed", route: "page" },
        });
      });
      await flush();
      expect(app2.text("page-alive")).toBe("alive");
      expect(app2.text("local-err")).toBe("widget failed");
      await app2.unmount();
    } finally {
      console.error = original;
    }
  });
});

describe("multipart forms, field errors, and transitions", () => {
  test("multipart Form and useAction send FormData without Content-Type and devtrace summarizes Files", async () => {
    devTrace.clear();
    let seenHeaders: Record<string, string> = {};
    let seenBody: unknown = null;

    function UploadPage() {
      const upload = useAction<{ title: string }, { ok: boolean }>("files.upload");
      return (
        <div>
          <Form action="files.upload" encType="multipart/form-data" data-testid="upload-form">
            <input name="title" defaultValue="Pic" />
            <button type="submit">Upload</button>
          </Form>
          <button
            data-testid="prog-upload"
            onClick={() => {
              const fd = new FormData();
              fd.append("title", "Avatar");
              fd.append("avatar", new File(["hello"], "avatar.png", { type: "image/png" }));
              void upload.submit(fd);
            }}
          >
            Prog
          </button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/_arc/dev/manifest") return manifestResponse();
      seenHeaders = (init?.headers ?? {}) as Record<string, string>;
      seenBody = init?.body;
      return ndjson({ kind: "action", ok: true, data: { ok: true } });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: UploadPage })}
        initialPayload={{ url: "/u", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={mockFetch}
      />
    );

    // 1. <Form encType="multipart/form-data"> sends FormData without Content-Type
    await act(async () => {
      const formEl = app.rootEl.querySelector('[data-testid="upload-form"]') as HTMLFormElement;
      formEl.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(seenBody instanceof FormData).toBe(true);
    expect(seenHeaders["Content-Type"]).toBeUndefined();

    // 2. Programmatic useAction().submit(FormData) sends FormData and devtrace summarizes File
    await app.click("prog-upload");
    expect(seenBody instanceof FormData).toBe(true);
    expect(seenHeaders["Content-Type"]).toBeUndefined();
    const traceEntry = [...devTrace.list()].reverse().find((r) => r.kind === "action");
    expect(traceEntry?.payload).toEqual({
      title: "Avatar",
      avatar: { file: "avatar.png", size: 5, type: "image/png" },
    });
    await app.unmount();
  });

  test("Form exposes fieldErrors via useFormState, supports resetOnSuccess, and typed onResult", async () => {
    const { Form: TypedForm } = createTypedHooks<
      { page: object },
      { "posts.create": { input: { title: string }; output: { id: string } } }
    >();

    let attempt = 0;
    let lastCreatedID = "";

    function SubmitStatus() {
      const { pending, error, fieldErrors } = useFormState();
      return (
        <div>
          <span data-testid="pending">{String(pending)}</span>
          <span data-testid="err">{error ?? ""}</span>
          <span data-testid="field-title">{fieldErrors.title ?? ""}</span>
        </div>
      );
    }

    function Page() {
      const actHook = useAction<{ title: string }, { id: string }>("posts.create");
      return (
        <div>
          <TypedForm
            action="posts.create"
            resetOnSuccess
            data-testid="form"
            onResult={(res) => {
              if (res.ok && res.data) lastCreatedID = res.data.id;
            }}
          >
            <input name="title" defaultValue="" data-testid="input" />
            <SubmitStatus />
            <button type="submit">Save</button>
          </TypedForm>
          <button data-testid="hook-submit" onClick={() => void actHook.submit({ title: "" })}>
            HookSubmit
          </button>
          <button data-testid="hook-reset" onClick={actHook.reset}>
            HookReset
          </button>
          <span data-testid="hook-field">{actHook.fieldErrors.title ?? ""}</span>
        </div>
      );
    }

    const mockFetch = (async () => {
      attempt++;
      if (attempt === 1 || attempt === 3) {
        return new Response(
          JSON.stringify({
            kind: "action",
            ok: false,
            error: "validation failed",
            fields: { title: "title is required" },
          }),
          { status: 422, headers: { "Content-Type": "application/x-ndjson" } }
        );
      }
      return ndjson({ kind: "action", ok: true, data: { id: "post-7" } });
    }) as unknown as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );

    const formEl = app.rootEl.querySelector('[data-testid="form"]') as HTMLFormElement;
    const inputEl = app.rootEl.querySelector('[data-testid="input"]') as HTMLInputElement;
    inputEl.value = "Draft";

    // Attempt 1 -> 422 with fieldErrors
    await act(async () => {
      formEl.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(app.text("err")).toBe("validation failed");
    expect(app.text("field-title")).toBe("title is required");
    expect(inputEl.value).toBe("Draft");

    // Attempt 2 -> 200 clears errors, resets form, invokes typed onResult
    await act(async () => {
      formEl.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(app.text("err")).toBe("");
    expect(app.text("field-title")).toBe("");
    expect(lastCreatedID).toBe("post-7");
    expect(inputEl.value).toBe("");

    // Attempt 3 via useAction -> sets fieldErrors, then reset() clears it
    await app.click("hook-submit");
    expect(app.text("hook-field")).toBe("title is required");
    await app.click("hook-reset");
    expect(app.text("hook-field")).toBe("");

    await app.unmount();
  });

  test("useOptimistic aligns with revalidation transitions and usePendingActions tracks active actions", async () => {
    let release!: () => void;
    let shouldFail = false;
    const itemsOnServer = ["First"];

    function Sidebar() {
      const pending = usePendingActions();
      return (
        <span data-testid="pending-actions">
          {pending.map((p) => `${p.name}:${(p.payload as { title: string }).title}`).join(",")}
        </span>
      );
    }

    function Page() {
      const data = useLoaderData<{ items: string[] }>();
      const create = useAction<{ title: string }, { ok: boolean }>("tasks.create");
      const [optimisticItems, addOptimistic] = useOptimistic(
        data.items,
        (state: string[], next: string) => [...state, next]
      );

      const submitTitle = (title: string) => {
        startTransition(async () => {
          addOptimistic(title);
          await create.submit({ title });
        });
      };

      return (
        <div>
          <Sidebar />
          <ul data-testid="items">
            {optimisticItems.map((it, idx) => (
              <li key={`${it}-${idx}`}>{it}</li>
            ))}
          </ul>
          <button data-testid="add-ok" onClick={() => submitTitle("Second")}>
            Add OK
          </button>
          <button data-testid="add-fail" onClick={() => submitTitle("WillRevert")}>
            Add Fail
          </button>
        </div>
      );
    }

    const mockFetch = (async (_input: RequestInfo | URL, init?: RequestInit) => {
      await new Promise<void>((resolve) => {
        release = resolve;
      });
      if (shouldFail) {
        return new Response(
          JSON.stringify({ kind: "action", ok: false, error: "rejected" }),
          { status: 422, headers: { "Content-Type": "application/x-ndjson" } }
        );
      }
      const parsed = JSON.parse(String(init?.body ?? "{}")) as { title: string };
      itemsOnServer.push(parsed.title);
      return ndjson(
        { kind: "action", ok: true, data: { ok: true } },
        {
          kind: "init",
          url: "/tasks",
          chain: ["page"],
          matches: [{ id: "page", data: { items: [...itemsOnServer] } }],
        }
      );
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/tasks", chain: ["page"], matches: [{ id: "page", data: { items: ["First"] } }] }}
        fetchImpl={mockFetch}
      />
    );

    // 1. Optimistic add shows immediately & usePendingActions reports it while in-flight
    await act(async () => {
      (app.rootEl.querySelector('[data-testid="add-ok"]') as HTMLElement).click();
    });
    expect([...app.rootEl.querySelectorAll('[data-testid="items"] li')].map((el) => el.textContent)).toEqual([
      "First",
      "Second",
    ]);
    expect(app.text("pending-actions")).toBe("tasks.create:Second");

    // Resolve -> confirmed server state replaces optimistic state seamlessly & pending clears
    await act(async () => {
      release();
    });
    await flush();
    expect([...app.rootEl.querySelectorAll('[data-testid="items"] li')].map((el) => el.textContent)).toEqual([
      "First",
      "Second",
    ]);
    expect(app.text("pending-actions")).toBe("");

    // 2. Failed 422 reverts optimistic item automatically
    shouldFail = true;
    await act(async () => {
      (app.rootEl.querySelector('[data-testid="add-fail"]') as HTMLElement).click();
    });
    expect([...app.rootEl.querySelectorAll('[data-testid="items"] li')].map((el) => el.textContent)).toEqual([
      "First",
      "Second",
      "WillRevert",
    ]);
    await act(async () => {
      release();
    });
    await flush();
    expect([...app.rootEl.querySelectorAll('[data-testid="items"] li')].map((el) => el.textContent)).toEqual([
      "First",
      "Second",
    ]);
    expect(app.text("pending-actions")).toBe("");

    await app.unmount();
  });

  test("submitAction catches network errors cleanly and concurrent submissions do not leave stale errors", async () => {
    devTrace.clear();
    let resolvers: Array<(res: Response) => void> = [];
    let mode: "network-error" | "concurrent" = "network-error";

    function Page() {
      const actHook = useAction<{ n: number }, { n: number }>("items.update");
      return (
        <div>
          <span data-testid="pending">{String(actHook.pending)}</span>
          <span data-testid="err">{actHook.error ?? ""}</span>
          <span data-testid="field">{actHook.fieldErrors.n ?? ""}</span>
          <span data-testid="data">{actHook.data?.n ?? ""}</span>
          <button data-testid="run1" onClick={() => void actHook.submit({ n: 1 })}>1</button>
          <button data-testid="run2" onClick={() => void actHook.submit({ n: 2 })}>2</button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      if (String(input) === "/_arc/dev/manifest") return manifestResponse();
      if (mode === "network-error") {
        throw new Error("offline");
      }
      return await new Promise<Response>((resolve) => {
        resolvers.push(resolve);
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/", chain: ["page"], matches: [{ id: "page", data: {} }], dev: devInfo() }}
        fetchImpl={mockFetch}
      />
    );

    // 1. Network error caught -> surfaces in hook.error and ends devTrace
    await app.click("run1");
    expect(app.text("err")).toBe("offline");
    expect(app.text("pending")).toBe("false");
    const lastTrace = [...devTrace.list()].reverse().find((r) => r.kind === "action");
    expect(lastTrace?.error).toBe("offline");
    expect(lastTrace?.end).toBeDefined();

    // 2. Concurrent submissions: #1 fails with 422 while #2 is still in flight; #2 succeeds and clears errors
    mode = "concurrent";
    await act(async () => {
      (app.rootEl.querySelector('[data-testid="run1"]') as HTMLElement).click();
    });
    await act(async () => {
      (app.rootEl.querySelector('[data-testid="run2"]') as HTMLElement).click();
    });
    expect(app.text("pending")).toBe("true");
    expect(resolvers.length).toBe(2);

    // Resolve #1 (stale) with 422 -> must NOT clear pending or clobber #2's state
    await act(async () => {
      resolvers[0](
        new Response(
          JSON.stringify({ kind: "action", ok: false, error: "bad 1", fields: { n: "stale" } }),
          { status: 422, headers: { "Content-Type": "application/x-ndjson" } }
        )
      );
    });
    await flush();
    expect(app.text("pending")).toBe("true");
    expect(app.text("field")).toBe("");

    // Resolve #2 (latest) with 200 -> pending becomes false, data=2, no stale errors
    await act(async () => {
      resolvers[1](ndjson({ kind: "action", ok: true, data: { n: 2 } }));
    });
    await flush();
    expect(app.text("pending")).toBe("false");
    expect(app.text("err")).toBe("");
    expect(app.text("field")).toBe("");
    expect(app.text("data")).toBe("2");
    await app.unmount();
  });
});

describe("layout reuse, prefetching, and pendingUrl", () => {
  test("sends intermediate layout keys in X-Arc-Loaded and exposes pendingUrl during navigation", async () => {
    let release!: () => void;
    const seenHeaders: Record<string, string>[] = [];

    function Root() {
      const { navigating, pendingUrl } = useNavigation();
      return (
        <div>
          <span data-testid="navigating">{String(navigating)}</span>
          <span data-testid="pending-url">{pendingUrl ?? ""}</span>
          <Link data-testid="go-settings" to="/projects/42/settings">Settings</Link>
          <Outlet />
        </div>
      );
    }
    function ProjectLayout() {
      const data = useLoaderData<{ id: string }>();
      const [expanded, setExpanded] = useState(false);
      return (
        <div>
          <span data-testid="proj">{data.id}</span>
          <button data-testid="expand" onClick={() => setExpanded((v) => !v)}>
            {expanded ? "expanded" : "collapsed"}
          </button>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async (_input: RequestInfo | URL, init?: RequestInit) => {
      seenHeaders.push((init?.headers ?? {}) as Record<string, string>);
      await new Promise<void>((resolve) => {
        release = resolve;
      });
      return ndjson({
        kind: "init",
        url: "/projects/42/settings",
        chain: ["root", "project", "settings"],
        layoutKeys: { root: "", project: "id=42" },
        matches: [{ id: "settings", data: { region: "us-east-1" } }],
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          root: Root,
          project: ProjectLayout,
          tasks: () => <span data-testid="view">tasks</span>,
          settings: () => <span data-testid="view">settings</span>,
        })}
        initialPayload={{
          url: "/projects/42/tasks",
          chain: ["root", "project", "tasks"],
          layoutKeys: { root: "", project: "id=42" },
          matches: [
            { id: "root", data: {} },
            { id: "project", data: { id: "42" } },
            { id: "tasks", data: {} },
          ],
        }}
        fetchImpl={mockFetch}
      />
    );

    await app.click("expand");
    expect(app.text("expand")).toBe("expanded");

    await act(async () => {
      (app.rootEl.querySelector('[data-testid="go-settings"]') as HTMLElement).click();
    });
    expect(app.text("navigating")).toBe("true");
    expect(app.text("pending-url")).toBe("/projects/42/settings");
    expect(seenHeaders[0]["X-Arc-Loaded"]).toBe("root,project:id=42");

    await act(async () => {
      release();
    });
    await flush();
    expect(app.text("navigating")).toBe("false");
    expect(app.text("pending-url")).toBe("");
    expect(app.text("view")).toBe("settings");
    expect(app.text("expand")).toBe("expanded");
    await app.unmount();
  });

  test("prefetch deduplicates in-flight requests, resolves prefetched defers, invalidates on actions, and ignores cross-origin/hash links", async () => {
    const calls: { url: string; headers: Record<string, string> }[] = [];
    let releaseSecond!: () => void;
    let version = 0;

    function DeferredCount({ promise }: { promise: Promise<number> }) {
      return <span data-testid="count">{use(promise)}</span>;
    }

    function Page() {
      const prefetch = usePrefetch();
      const mutate = useAction("items.mutate");
      const data = useLoaderData<{ label: string; count?: Promise<number> }>();
      return (
        <div>
          <span data-testid="label">{data.label}</span>
          {data.count && (
            <Suspense fallback={<span data-testid="count">loading</span>}>
              <DeferredCount promise={data.count} />
            </Suspense>
          )}
          <Link data-testid="to-a" to="/a" prefetch="intent">A</Link>
          <Link data-testid="to-b" to="/b">B</Link>
          <button data-testid="pf-b" onClick={() => prefetch("/b")}>PF B</button>
          <button data-testid="pf-bad" onClick={() => { prefetch("https://evil.example/x"); prefetch("//evil.example/x"); prefetch("#local"); }}>PF Bad</button>
          <button data-testid="mutate" onClick={() => void mutate.submit({})}>Mutate</button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = (init?.headers ?? {}) as Record<string, string>;
      calls.push({ url, headers });
      if (url === "/_arc/action/items.mutate") {
        return ndjson({ kind: "action", ok: true });
      }
      if (url === "/b") {
        await new Promise<void>((resolve) => {
          releaseSecond = resolve;
        });
      }
      version++;
      return ndjson(
        {
          kind: "init",
          url,
          chain: ["page"],
          matches: [{ id: "page", data: { label: `${url}#v${version}`, count: { $defer: 1 } } }],
        },
        { kind: "defer", id: 1, ok: true, value: version * 10 }
      );
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/start", chain: ["page"], matches: [{ id: "page", data: { label: "start" } }] }}
        fetchImpl={mockFetch}
      />
    );

    // 1. Cross-origin and hash-only URLs are never prefetched
    await app.click("pf-bad");
    expect(calls.length).toBe(0);

    // 2. <Link prefetch="intent"> prefetches after 60ms hover and click consumes cache (1 fetch total)
    await act(async () => {
      app.rootEl
        .querySelector('[data-testid="to-a"]')!
        .dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
      await new Promise((r) => setTimeout(r, 80));
    });
    expect(calls.length).toBe(1);
    expect(calls[0].url).toBe("/a");
    expect(calls[0].headers["X-Arc-Prefetch"]).toBe("1");

    await app.click("to-a");
    expect(calls.length).toBe(1);
    expect(app.text("label")).toBe("/a#v1");
    expect(app.text("count")).toBe("10");

    // 3. Clicking while prefetch is still in-flight attaches without issuing a 2nd request
    await app.click("pf-b");
    expect(calls.length).toBe(2);
    await act(async () => {
      (app.rootEl.querySelector('[data-testid="to-b"]') as HTMLElement).click();
    });
    expect(calls.length).toBe(2);
    await act(async () => {
      releaseSecond();
    });
    await flush();
    expect(app.text("label")).toBe("/b#v2");
    expect(app.text("count")).toBe("20");

    // 4. Prefetch /a again, then run an action -> prefetch cache is invalidated so click fetches fresh!
    await act(async () => {
      app.rootEl
        .querySelector('[data-testid="to-a"]')!
        .dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
      await new Promise((r) => setTimeout(r, 80));
    });
    expect(calls.length).toBe(3); // prefetch /a
    await app.click("mutate"); // action invalidates cache
    expect(calls.length).toBe(4);
    await app.click("to-a"); // must fetch fresh, not stale prefetched /a
    expect(calls.length).toBe(5);
    expect(app.text("label")).toBe("/a#v4");

    await app.unmount();
  });

  test("Link prefetch='render' uses IntersectionObserver and respects saveData", async () => {
    const fetched: string[] = [];
    let callback: ((entries: { isIntersecting: boolean }[]) => void) | null = null;
    class FakeObserver {
      constructor(cb: (entries: { isIntersecting: boolean }[]) => void) {
        callback = cb;
      }
      observe() {}
      disconnect() {}
    }
    const origIO = (globalThis as { IntersectionObserver?: unknown }).IntersectionObserver;
    Object.assign(globalThis, { IntersectionObserver: FakeObserver });

    const mockFetch = (async (input: RequestInfo | URL) => {
      fetched.push(String(input));
      return ndjson({ kind: "init", url: String(input), chain: ["page"], matches: [{ id: "page", data: {} }] });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: () => <Link to="/visible" prefetch="render">Visible</Link> })}
        initialPayload={{ url: "/", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );
    await act(async () => {
      callback?.([{ isIntersecting: true }]);
    });
    expect(fetched).toEqual(["/visible"]);
    await app.unmount();

    // Now test saveData=true prevents automatic render prefetch
    fetched.length = 0;
    callback = null;
    const origConn = (navigator as Navigator & { connection?: unknown }).connection;
    Object.defineProperty(navigator, "connection", { value: { saveData: true }, configurable: true });
    const app2 = await mount(
      <ArcProvider
        routes={defineRoutes({ page: () => <Link to="/saved" prefetch="render">Saved</Link> })}
        initialPayload={{ url: "/", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );
    expect(callback).toBeNull();
    expect(fetched).toEqual([]);
    await app2.unmount();

    Object.defineProperty(navigator, "connection", { value: origConn, configurable: true });
    Object.assign(globalThis, { IntersectionObserver: origIO });
  });

  test("failed layout is excluded from X-Arc-Loaded, prefetch skips 5xx caching and backslash URLs, and render observer stays stable across re-renders", async () => {
    const seenHeaders: Record<string, string>[] = [];
    let prefetchCalls = 0;
    let observerCount = 0;

    class CountingObserver {
      constructor() {
        observerCount++;
      }
      observe() {}
      disconnect() {}
    }
    const origIO = (globalThis as { IntersectionObserver?: unknown }).IntersectionObserver;
    Object.assign(globalThis, { IntersectionObserver: CountingObserver });

    try {
      function Root() {
        const [n, setN] = useState(0);
        const prefetch = usePrefetch();
        return (
          <div>
            <button data-testid="rerender" onClick={() => setN((v) => v + 1)}>{n}</button>
            <Link data-testid="go-settings" to="/projects/999/settings">Settings</Link>
            <Link data-testid="go-flaky" to="/flaky" prefetch="render">Flaky</Link>
            <button data-testid="pf-backslash" onClick={() => prefetch("/\\evil.example")}>BS</button>
            <button data-testid="pf-flaky" onClick={() => prefetch("/flaky")}>PF Flaky</button>
            <Outlet />
          </div>
        );
      }

      const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const headers = (init?.headers ?? {}) as Record<string, string>;
        seenHeaders.push(headers);
        if (url === "/flaky") {
          prefetchCalls++;
          if (prefetchCalls === 1) {
            return new Response(
              JSON.stringify({ kind: "error", error: { status: 500, message: "transient" } }),
              { status: 500, headers: { "Content-Type": "application/x-ndjson" } }
            );
          }
          return ndjson({ kind: "init", url: "/flaky", chain: ["root", "flaky"], matches: [{ id: "flaky", data: {} }] });
        }
        return ndjson({
          kind: "init",
          url,
          chain: ["root", "project", "settings"],
          layoutKeys: { root: "", project: "id=999" },
          matches: [
            { id: "project", data: { id: "999" } },
            { id: "settings", data: {} },
          ],
        });
      }) as typeof fetch;

      const app = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: Root,
            project: { component: () => <Outlet />, error: () => <span data-testid="proj-err">403</span> },
            tasks: () => null,
            settings: () => <span data-testid="settings-ok">ok</span>,
            flaky: () => <span data-testid="flaky-ok">recovered</span>,
          })}
          initialPayload={{
            url: "/projects/999/tasks",
            chain: ["root", "project", "tasks"],
            layoutKeys: { root: "", project: "id=999" },
            matches: [{ id: "root", data: {} }],
            error: { status: 403, message: "forbidden", route: "project" },
          }}
          fetchImpl={mockFetch}
        />
      );

      // 1. Parent re-renders must NOT recreate IntersectionObserver for <Link prefetch="render">
      expect(observerCount).toBe(1);
      await app.click("rerender");
      await app.click("rerender");
      expect(observerCount).toBe(1);

      // 2. Backslash protocol-relative URL is blocked from prefetching
      await app.click("pf-backslash");
      expect(seenHeaders.length).toBe(0);

      // 3. Soft nav after failed layout "project" sends ONLY X-Arc-Loaded: root (never project:id=999)
      await app.click("go-settings");
      expect(seenHeaders[0]["X-Arc-Loaded"]).toBe("root");
      expect(app.text("settings-ok")).toBe("ok");

      // 4. Prefetch returning 500 is NOT cached -> clicking /flaky retries and succeeds
      await app.click("pf-flaky");
      await flush();
      expect(prefetchCalls).toBe(1);
      await app.click("go-flaky");
      expect(prefetchCalls).toBe(2);
      expect(app.text("flaky-ok")).toBe("recovered");

      await app.unmount();
    } finally {
      Object.assign(globalThis, { IntersectionObserver: origIO });
    }
  });
});

describe("slice 1 reliability fixes", () => {
  test("DeferStore revives nested $defer frames in both outer-first and inner-first arrival order", async () => {
    const outerFirst = new DeferStore();
    const p1 = outerFirst.get(1) as Promise<{ label: string; child: Promise<string> }>;
    outerFirst.push({ kind: "defer", id: 1, ok: true, value: { label: "outer", child: { $defer: 2 } } });
    const resolved1 = await p1;
    expect(resolved1.label).toBe("outer");
    expect(resolved1.child).toBeInstanceOf(Promise);
    outerFirst.push({ kind: "defer", id: 2, ok: true, value: "inner-after" });
    expect(await resolved1.child).toBe("inner-after");

    const innerFirst = new DeferStore();
    innerFirst.push({ kind: "defer", id: 2, ok: true, value: "inner-before" });
    innerFirst.push({ kind: "defer", id: 1, ok: true, value: { child: { $defer: 2 } } });
    const resolved2 = (await innerFirst.get(1)) as { child: Promise<string> };
    expect(resolved2.child).toBeInstanceOf(Promise);
    expect(await resolved2.child).toBe("inner-before");

    // Existing Promise instances pass through reviveData unchanged.
    const existing = Promise.resolve("ok");
    expect(reviveData(existing, outerFirst)).toBe(existing);
  });

  test("soft navigation prunes unmounted route data and heads while preserving reused layouts", async () => {
    let latestDataKeys: string[] = [];
    let latestHeadKeys: string[] = [];

    function Root() {
      const { state } = useRouterInternals();
      latestDataKeys = Object.keys(state.dataByID).sort();
      latestHeadKeys = Object.keys(state.headByID).sort();
      return (
        <div>
          <Link data-testid="go-b" to="/b">B</Link>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async () =>
      ndjson({
        kind: "init",
        url: "/b",
        chain: ["root", "b"],
        matches: [{ id: "b", data: { page: "B" } }],
        heads: { b: { title: "B" } },
      })) as unknown as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          root: Root,
          a: () => <span data-testid="page">A</span>,
          b: () => <span data-testid="page">{useLoaderData<{ page: string }>("b").page}</span>,
        })}
        initialPayload={{
          url: "/a",
          chain: ["root", "a"],
          matches: [
            { id: "root", data: { site: "Arc" } },
            { id: "a", data: { secret: "old-route-data" } },
          ],
          heads: { root: { title: "Arc", description: "Layout" }, a: { title: "A" } },
        }}
        fetchImpl={mockFetch}
      />
    );

    expect(latestDataKeys).toEqual(["a", "root"]);
    expect(latestHeadKeys).toEqual(["a", "root"]);

    await app.click("go-b");
    expect(app.text("page")).toBe("B");
    expect(latestDataKeys).toEqual(["b", "root"]);
    expect(latestHeadKeys).toEqual(["b", "root"]);
    expect(document.title).toBe("B");
    expect(document.head.querySelector('meta[name="description"]')?.getAttribute("content")).toBe("Layout");

    await app.unmount();
  });

  test("concurrent actions ignore stale revalidation frames without dropping their own result or suppressing valid updates after a 422", async () => {
    type Gate = { resolve: (res: Response) => void };
    const gates: Record<string, Gate> = {};
    const results: Record<string, { ok: boolean; data?: unknown; error?: string; fields?: Record<string, string> }> = {};

    function Page() {
      const data = useLoaderData<{ version: string }>();
      const act = useAction<{ id: string }, { id: string }>("items.update");
      return (
        <div>
          <span data-testid="ver">{data.version}</span>
          <Link data-testid="nav-other" to="/other">Other</Link>
          <button
            data-testid="a1"
            onClick={() => void act.submit({ id: "a1" }).then((r) => (results.a1 = r))}
          >
            A1
          </button>
          <button
            data-testid="a2"
            onClick={() => void act.submit({ id: "a2" }).then((r) => (results.a2 = r))}
          >
            A2
          </button>
          <button
            data-testid="a3"
            onClick={() => void act.submit({ id: "a3" }).then((r) => (results.a3 = r))}
          >
            A3
          </button>
          <button
            data-testid="a4"
            onClick={() => void act.submit({ id: "a4" }).then((r) => (results.a4 = r))}
          >
            A4
          </button>
          <button
            data-testid="a5"
            onClick={() => void act.submit({ id: "a5" }).then((r) => (results.a5 = r))}
          >
            A5
          </button>
        </div>
      );
    }

    const mockFetch = ((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/other") {
        return Promise.resolve(
          ndjson({ kind: "init", url: "/other", chain: ["other"], matches: [{ id: "other", data: {} }] })
        );
      }
      const { id } = JSON.parse(String(init?.body ?? "{}")) as { id: string };
      return new Promise<Response>((resolve) => {
        gates[id] = { resolve };
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          page: Page,
          other: () => <span data-testid="other">Other</span>,
        })}
        initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: { version: "v0" } }] }}
        fetchImpl={mockFetch}
      />
    );

    // Scenario A: Slow a1 starts, fast a2 starts & finishes with v2, then slow a1 finishes with stale v1 -> stays v2, a1 still returns its own result.
    await app.click("a1");
    await app.click("a2");
    await act(async () => {
      gates.a2.resolve(
        ndjson(
          { kind: "action", ok: true, data: { id: "a2" } },
          { kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: { version: "v2" } }] }
        )
      );
    });
    await flush();
    expect(app.text("ver")).toBe("v2");

    await act(async () => {
      gates.a1.resolve(
        ndjson(
          { kind: "action", ok: true, data: { id: "a1" } },
          { kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: { version: "v1-stale" } }] }
        )
      );
    });
    await flush();
    expect(app.text("ver")).toBe("v2");
    expect(results.a1).toEqual({ ok: true, data: { id: "a1" }, error: undefined, fields: undefined });

    // Scenario B: Slow valid a3 starts, fast invalid a4 returns 422 (no init), then a3 finishes -> a3's v3 MUST still apply!
    await app.click("a3");
    await app.click("a4");
    await act(async () => {
      gates.a4.resolve(
        new Response(JSON.stringify({ kind: "action", ok: false, error: "invalid" }), {
          status: 422,
          headers: { "Content-Type": "application/x-ndjson" },
        })
      );
    });
    await flush();
    expect(results.a4.ok).toBe(false);

    await act(async () => {
      gates.a3.resolve(
        ndjson(
          { kind: "action", ok: true, data: { id: "a3" } },
          { kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: { version: "v3" } }] }
        )
      );
    });
    await flush();
    expect(app.text("ver")).toBe("v3");

    // Scenario C: Action a5 starts, user navigates to /other, then a5 finishes -> stays on /other!
    await app.click("a5");
    await app.click("nav-other");
    expect(app.text("other")).toBe("Other");

    await act(async () => {
      gates.a5.resolve(
        ndjson(
          { kind: "action", ok: true, data: { id: "a5" } },
          { kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: { version: "v5-old-page" } }] }
        )
      );
    });
    await flush();
    expect(app.text("other")).toBe("Other");
    expect(results.a5).toEqual({ ok: true, data: { id: "a5" }, error: undefined, fields: undefined });

    await app.unmount();
  });

  test("DeferStore resolves direct $defer-in-$defer cleanly for React 19 use(), rejections, and self-cycles", async () => {
    function Inner({ promise }: { promise: Promise<string> }) {
      return <span data-testid="val">{use(promise)}</span>;
    }
    function Page() {
      const data = useLoaderData<{ item: Promise<string> }>();
      return (
        <Suspense fallback={<span data-testid="val">loading</span>}>
          <Inner promise={data.item} />
        </Suspense>
      );
    }

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{
          url: "/nested",
          chain: ["page"],
          matches: [{ id: "page", data: { item: { $defer: 1 } } }],
        }}
      />
    );
    expect(app.text("val")).toBe("loading");

    // Outer frame 1 resolves directly to pending $defer 2 -> stays suspended, does not render Promise object.
    await act(async () => {
      window.__ARC_PUSH__?.({ kind: "defer", id: 1, ok: true, value: { $defer: 2 } });
    });
    expect(app.text("val")).toBe("loading");

    // Inner frame 2 fulfills -> React 19 use() unwraps to "resolved-inner".
    await act(async () => {
      window.__ARC_PUSH__?.({ kind: "defer", id: 2, ok: true, value: "resolved-inner" });
    });
    expect(app.text("val")).toBe("resolved-inner");
    await app.unmount();

    // Rejection of direct inner $defer and circular self-reference settle cleanly without unhandled rejections.
    const rejStore = new DeferStore();
    const pRej = rejStore.get(1);
    rejStore.push({ kind: "defer", id: 1, ok: true, value: { $defer: 2 } });
    rejStore.push({ kind: "defer", id: 2, ok: false, error: "inner failed" });
    await expect(pRej).rejects.toThrow("inner failed");
    expect((pRej as { status?: string }).status).toBe("rejected");

    const cycStore = new DeferStore();
    const pCyc = cycStore.get(1);
    cycStore.push({ kind: "defer", id: 1, ok: true, value: { $defer: 1 } });
    await expect(pCyc).rejects.toThrow("circular defer reference");
  });

  test("partial error frame prunes failed route head metadata while preserving ancestor layout head", async () => {
    document.head.innerHTML = `<title>First Post</title><meta name="description" content="Post 1">`;
    let latestHeadKeys: string[] = [];

    function Root() {
      const { state } = useRouterInternals();
      latestHeadKeys = Object.keys(state.headByID).sort();
      return (
        <div>
          <Link data-testid="go-404" to="/posts/999">Missing</Link>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async () =>
      new Response(
        JSON.stringify({
          kind: "error",
          url: "/posts/999",
          chain: ["root", "post"],
          matches: [],
          heads: {},
          error: { status: 404, message: "post not found", route: "post" },
        }),
        { status: 404, headers: { "Content-Type": "application/x-ndjson" } }
      )) as unknown as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          root: Root,
          post: {
            component: () => <span data-testid="post">Post 1</span>,
            error: ({ error }) => <span data-testid="err">{error.message}</span>,
          },
        })}
        initialPayload={{
          url: "/posts/1",
          chain: ["root", "post"],
          matches: [
            { id: "root", data: {} },
            { id: "post", data: {} },
          ],
          heads: {
            root: { title: "Site" },
            post: { title: "First Post", description: "Post 1" },
          },
        }}
        fetchImpl={mockFetch}
      />
    );

    await app.click("go-404");
    expect(app.text("err")).toBe("post not found");
    expect(latestHeadKeys).toEqual(["root"]);
    expect(document.title).toBe("Site");
    expect(document.head.querySelector('meta[name="description"]')).toBeNull();

    await app.unmount();
  });

  test("action started during pending navigation, in-flight revalidate vs action, and non-chain error frame ordering", async () => {
    type Gate = { resolve: (res: Response) => void };
    const gates: Record<string, Gate> = {};

    function Page() {
      const data = useLoaderData<{ version: string }>();
      const { revalidate, error } = useNavigation();
      const act = useAction<{ id: string }, unknown>("items.update");
      return (
        <div>
          <span data-testid="ver">{data.version}</span>
          <span data-testid="err">{error?.message ?? "none"}</span>
          <Link data-testid="go-b" to="/b">B</Link>
          <button data-testid="reval" onClick={() => void revalidate()}>Reval</button>
          <button data-testid="act-mid-nav" onClick={() => void act.submit({ id: "mid-nav" })}>MidNav</button>
          <button data-testid="act-reval-win" onClick={() => void act.submit({ id: "reval-win" })}>RevalWin</button>
          <button data-testid="act-slow" onClick={() => void act.submit({ id: "slow" })}>Slow</button>
          <button data-testid="act-err" onClick={() => void act.submit({ id: "err" })}>Err</button>
        </div>
      );
    }

    const mockFetch = ((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/b") {
        return new Promise<Response>((resolve) => {
          gates.navB = { resolve };
        });
      }
      if (url === "/a") {
        return new Promise<Response>((resolve) => {
          gates.revalA = { resolve };
        });
      }
      const { id } = JSON.parse(String(init?.body ?? "{}")) as { id: string };
      return new Promise<Response>((resolve) => {
        gates[id] = { resolve };
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          page: Page,
          b: () => <span data-testid="page-b">Page B</span>,
        })}
        initialPayload={{ url: "/a", chain: ["page"], matches: [{ id: "page", data: { version: "v0" } }] }}
        fetchImpl={mockFetch}
      />
    );

    // 1. In-flight revalidate starts, newer action commits v1, then stale revalidate returns v0 -> stays v1.
    await app.click("reval");
    await app.click("act-reval-win");
    await act(async () => {
      gates["reval-win"].resolve(
        ndjson(
          { kind: "action", ok: true },
          { kind: "init", url: "/a", chain: ["page"], matches: [{ id: "page", data: { version: "v1" } }] }
        )
      );
    });
    await flush();
    expect(app.text("ver")).toBe("v1");

    await act(async () => {
      gates.revalA.resolve(
        ndjson({ kind: "init", url: "/a", chain: ["page"], matches: [{ id: "page", data: { version: "v0-stale" } }] })
      );
    });
    await flush();
    expect(app.text("ver")).toBe("v1");

    // 2. Slow action starts, newer action fails revalidation with non-chain error frame -> slow action cannot wipe error.
    await app.click("act-slow");
    await app.click("act-err");
    await act(async () => {
      gates.err.resolve(
        ndjson(
          { kind: "action", ok: true },
          { kind: "error", error: { message: "reval exploded" } }
        )
      );
    });
    await flush();
    expect(app.text("err")).toBe("reval exploded");

    await act(async () => {
      gates.slow.resolve(
        ndjson(
          { kind: "action", ok: true },
          { kind: "init", url: "/a", chain: ["page"], matches: [{ id: "page", data: { version: "v-old" } }] }
        )
      );
    });
    await flush();
    expect(app.text("err")).toBe("reval exploded");
    expect(app.text("ver")).toBe("v1");

    // 3. Navigation to /b starts, action submitted on /a while /b is in flight, /b commits, then /a action finishes -> stays on /b.
    await app.click("go-b");
    await app.click("act-mid-nav");
    await act(async () => {
      gates.navB.resolve(
        ndjson({ kind: "init", url: "/b", chain: ["b"], matches: [{ id: "b", data: {} }] })
      );
    });
    await flush();
    expect(app.text("page-b")).toBe("Page B");

    await act(async () => {
      gates["mid-nav"].resolve(
        ndjson(
          { kind: "action", ok: true },
          { kind: "init", url: "/a", chain: ["page"], matches: [{ id: "page", data: { version: "yank-back" } }] }
        )
      );
    });
    await flush();
    expect(app.text("page-b")).toBe("Page B");

    await app.unmount();
  });
});

describe("rich head, TitleTemplate, and managed head tags", () => {
  test("resolveHead and soft nav compose TitleTemplate from reused layout, sync html attrs, and clean managed tags without touching non-arc tags", async () => {
    document.head.innerHTML = [
      `<meta charset="utf-8">`,
      `<link rel="stylesheet" href="/assets/app.css">`,
      `<title>Arc Home</title>`,
      `<meta data-arc-head="1" name="theme-color" content="#111111">`,
      `<link data-arc-head="1" rel="icon" href="/favicon.ico">`,
      `<script data-arc-head="1" type="application/ld+json">{"@type":"WebSite"}</script>`,
    ].join("");
    document.documentElement.setAttribute("lang", "en");
    document.documentElement.removeAttribute("dir");
    document.documentElement.className = "dark theme-landing";

    function Root() {
      return (
        <div>
          <Link data-testid="to-post" to="/posts/1">Post</Link>
          <Link data-testid="to-plain" to="/plain">Plain</Link>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/posts/1") {
        // Root layout is reused (omitted from frame.heads); child uses $& in title to verify safe replace.
        return ndjson({
          kind: "init",
          url: "/posts/1",
          chain: ["root", "post"],
          matches: [{ id: "post", data: {} }],
          heads: {
            post: {
              title: "Save $& 50%",
              description: "Post desc",
              robots: "noindex",
              ogDescription: "OG post desc",
              ogType: "article",
              ogUrl: "https://example.com/posts/1",
              twitterCard: "summary_large_image",
              lang: "fr",
              dir: "rtl",
              htmlClass: "article-view",
              meta: [
                { name: "theme-color", content: "#222222" },
                { property: "article:author", content: "Ada" },
              ],
              links: [{ rel: "alternate", href: "/rss.xml", type: "application/rss+xml" }],
              jsonLd: { "@context": "https://schema.org", "@type": "Article", headline: "Save $& 50%" },
            },
          },
        });
      }
      return ndjson({
        kind: "init",
        url: "/plain",
        chain: ["root", "plain"],
        matches: [{ id: "plain", data: {} }],
        heads: {},
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: Root, home: () => null, post: () => null, plain: () => null })}
        initialPayload={{
          url: "/",
          chain: ["root", "home"],
          matches: [
            { id: "root", data: {} },
            { id: "home", data: {} },
          ],
          heads: {
            root: {
              title: "Arc Home",
              titleTemplate: "%s · Arc",
              meta: [{ name: "theme-color", content: "#111111" }],
              links: [{ rel: "icon", href: "/favicon.ico" }],
            },
            home: {
              htmlClass: "theme-landing",
              jsonLd: { "@type": "WebSite" },
            },
          },
        }}
        fetchImpl={mockFetch}
      />
    );

    // 1. Navigate to /posts/1 -> TitleTemplate from reused root layout composes safely with $& in title.
    await app.click("to-post");
    expect(document.title).toBe("Save $& 50% · Arc");
    expect(document.documentElement.getAttribute("lang")).toBe("fr");
    expect(document.documentElement.getAttribute("dir")).toBe("rtl");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(document.documentElement.classList.contains("theme-landing")).toBe(false);
    expect(document.documentElement.classList.contains("article-view")).toBe(true);
    expect(document.head.querySelector('meta[name="robots"]')?.getAttribute("content")).toBe("noindex");
    expect(document.head.querySelector('meta[property="og:description"]')?.getAttribute("content")).toBe("OG post desc");
    expect(document.head.querySelector('meta[property="og:type"]')?.getAttribute("content")).toBe("article");
    expect(document.head.querySelector('meta[property="og:url"]')?.getAttribute("content")).toBe("https://example.com/posts/1");
    expect(document.head.querySelector('meta[name="twitter:card"]')?.getAttribute("content")).toBe("summary_large_image");
    // Managed meta deduplicates theme-color (child wins) and adds article:author.
    const themeMetas = document.head.querySelectorAll('meta[data-arc-head="1"][name="theme-color"]');
    expect(themeMetas.length).toBe(1);
    expect(themeMetas[0].getAttribute("content")).toBe("#222222");
    expect(document.head.querySelector('meta[data-arc-head="1"][property="article:author"]')?.getAttribute("content")).toBe("Ada");
    // Managed links keep root icon and append post rss alternate; non-arc stylesheet untouched.
    expect(document.head.querySelector('link[rel="stylesheet"]')?.getAttribute("href")).toBe("/assets/app.css");
    expect(document.head.querySelector('link[data-arc-head="1"][rel="icon"]')?.getAttribute("href")).toBe("/favicon.ico");
    expect(document.head.querySelector('link[data-arc-head="1"][rel="alternate"]')?.getAttribute("href")).toBe("/rss.xml");
    // Managed JSON-LD updated cleanly.
    const ldScripts = document.head.querySelectorAll('script[data-arc-head="1"][type="application/ld+json"]');
    expect(ldScripts.length).toBe(1);
    expect(JSON.parse(ldScripts[0].textContent ?? "{}")).toEqual({
      "@context": "https://schema.org",
      "@type": "Article",
      headline: "Save $& 50%",
    });

    // 2. Navigate to /plain (no child head) -> reverts to root title, resets lang/dir/htmlClass, keeps non-arc "dark" class and stylesheet.
    await app.click("to-plain");
    expect(document.title).toBe("Arc Home");
    expect(document.documentElement.getAttribute("lang")).toBe("en");
    expect(document.documentElement.hasAttribute("dir")).toBe(false);
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect(document.documentElement.classList.contains("article-view")).toBe(false);
    expect(document.head.querySelector('meta[name="robots"]')).toBeNull();
    expect(document.head.querySelector('script[data-arc-head="1"][type="application/ld+json"]')).toBeNull();
    expect(document.head.querySelector('link[rel="stylesheet"]')?.getAttribute("href")).toBe("/assets/app.css");
    expect(document.head.querySelector('meta[data-arc-head="1"][name="theme-color"]')?.getAttribute("content")).toBe("#111111");

    await app.unmount();
  });

  test("devtools HeadTab displays composed TitleTemplate, robots, twitterCard, and ogDescription", async () => {
    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: () => <Outlet />, post: () => null })}
        initialPayload={{
          url: "/posts/1",
          chain: ["root", "post"],
          matches: [
            { id: "root", data: {} },
            { id: "post", data: {} },
          ],
          heads: {
            root: { title: "Site", titleTemplate: "%s · Site" },
            post: {
              title: "Hello",
              robots: "index, follow",
              ogDescription: "Social desc",
              twitterCard: "summary_large_image",
            },
          },
          dev: devInfo(),
        }}
        fetchImpl={(async () => manifestResponse()) as unknown as typeof fetch}
      />
    );

    const shadow = await openDevToolsTab("head");
    const text = shadow.querySelector(".body")?.textContent ?? "";
    expect(text).toContain("titleHello · Site");
    expect(text).toContain("robotsindex, follow");
    expect(text).toContain("twitterCardsummary_large_image");
    expect(text).toContain("Social desc");
    await app.unmount();
  });

  test("applyHead preserves standard tag when prior route used Head.Meta, cleans html attrs across suspended transitions, and applies error title fallback", async () => {
    document.head.innerHTML = `<meta data-arc-head="1" name="robots" content="noindex">`;
    document.documentElement.setAttribute("lang", "en");
    document.documentElement.removeAttribute("dir");
    document.documentElement.removeAttribute("class");

    let releaseSuspend!: () => void;
    const suspendGate = new Promise<void>((resolve) => {
      releaseSuspend = resolve;
    });
    let suspendedOnce = false;
    function SuspendedArPage() {
      if (!suspendedOnce) {
        throw suspendGate;
      }
      return <span>AR</span>;
    }

    function Root() {
      return (
        <div>
          <Link data-testid="to-std" to="/std">Std</Link>
          <Link data-testid="to-ar" to="/ar">Ar</Link>
          <Link data-testid="to-plain" to="/plain">Plain</Link>
          <Link data-testid="to-401" to="/auth">Auth</Link>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/std") {
        return ndjson({
          kind: "init",
          url: "/std",
          chain: ["root", "std"],
          matches: [{ id: "std", data: {} }],
          heads: { std: { robots: "index, follow" } },
        });
      }
      if (url === "/ar") {
        return ndjson({
          kind: "init",
          url: "/ar",
          chain: ["root", "ar"],
          matches: [{ id: "ar", data: {} }],
          heads: { ar: { lang: "ar", dir: "rtl", htmlClass: "rtl-page" } },
        });
      }
      if (url === "/plain") {
        return ndjson({
          kind: "init",
          url: "/plain",
          chain: ["root", "plain"],
          matches: [{ id: "plain", data: {} }],
          heads: {},
        });
      }
      return new Response(
        JSON.stringify({
          kind: "error",
          url: "/auth",
          chain: ["root", "auth"],
          matches: [],
          heads: {},
          title: "401 Unauthorized",
          error: { status: 401, message: "sign in", route: "auth" },
        }) + "\n",
        { status: 401, headers: { "Content-Type": "application/x-ndjson; charset=utf-8" } }
      );
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({
          root: Root,
          start: () => null,
          std: () => null,
          ar: SuspendedArPage,
          plain: () => null,
          auth: () => null,
        })}
        initialPayload={{
          url: "/",
          chain: ["root", "start"],
          matches: [
            { id: "root", data: {} },
            { id: "start", data: {} },
          ],
          heads: {
            start: { meta: [{ name: "robots", content: "noindex" }] },
          },
        }}
        fetchImpl={mockFetch}
      />
    );

    // 1. Navigating from Head.Meta(robots) -> Head.Robots must NOT delete the new robots tag.
    await app.click("to-std");
    const robots = document.head.querySelector('meta[name="robots"]');
    expect(robots?.getAttribute("content")).toBe("index, follow");
    expect(robots?.hasAttribute("data-arc-head")).toBe(false);

    // 2. Start suspended transition to /ar (applies lang/dir/htmlClass to DOM immediately), then navigate to /plain before /ar commits.
    await app.click("to-ar");
    expect(document.documentElement.getAttribute("lang")).toBe("ar");
    expect(document.documentElement.getAttribute("dir")).toBe("rtl");
    expect(document.documentElement.classList.contains("rtl-page")).toBe(true);

    await app.click("to-plain");
    expect(document.documentElement.getAttribute("lang")).toBe("en");
    expect(document.documentElement.hasAttribute("dir")).toBe(false);
    expect(document.documentElement.classList.contains("rtl-page")).toBe(false);

    // 3. Empty-title 401 error frame falls back to server-provided status title matching SSR.
    await app.click("to-401");
    expect(document.title).toBe("401 Unauthorized");

    suspendedOnce = true;
    releaseSuspend();
    await app.unmount();
  });
});

describe("slice 3 data layer: useQuery, useFetcher, scoped revalidation, SWR cache, and cache purge", () => {
  test("useQuery fetches typed GET query, encodes sorted params, aborts stale fetches, and respects enabled/staleTime/refetch", async () => {
    const requests: string[] = [];
    const aborts: string[] = [];

    function SearchPage() {
      const [q, setQ] = useState("a");
      const [enabled, setEnabled] = useState(true);
      const res = useQuery<{ q: string; tags?: string[] }, { items: string[] }>(
        "users.search",
        { tags: ["go", "react"], q },
        { enabled, staleTime: 60_000 }
      );
      return (
        <div>
          <span data-testid="loading">{String(res.loading)}</span>
          <span data-testid="fetching">{String(res.fetching)}</span>
          <span data-testid="data">{res.data ? res.data.items.join(",") : "none"}</span>
          <span data-testid="error">{res.error ?? "none"}</span>
          <button data-testid="set-b" onClick={() => setQ("b")}>B</button>
          <button data-testid="set-a" onClick={() => setQ("a")}>A</button>
          <button data-testid="set-c" onClick={() => setQ("c")}>C</button>
          <button data-testid="disable" onClick={() => setEnabled(false)}>Disable</button>
          <button data-testid="refetch" onClick={() => void res.refetch()}>Refetch</button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      requests.push(url);
      init?.signal?.addEventListener("abort", () => aborts.push(url));
      if (url.includes("q=b")) {
        return new Response(JSON.stringify({ ok: true, data: { items: ["bob"] } }), {
          headers: { "Content-Type": "application/json" },
        });
      }
      if (requests.filter((u) => u === url).length === 1) {
        return new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () =>
            reject(Object.assign(new Error("aborted"), { name: "AbortError" }))
          );
        });
      }
      return new Response(JSON.stringify({ ok: true, data: { items: ["ada-2"] } }), {
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ search: SearchPage })}
        initialPayload={{ url: "/search", chain: ["search"], matches: [{ id: "search", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );

    const urlA = "/_arc/query/users.search?q=a&tags=go&tags=react";
    expect(requests).toEqual([urlA]);
    expect(app.text("loading")).toBe("true");

    // Switching q=a -> q=b aborts the in-flight q=a request and loads q=b.
    await app.click("set-b");
    await flush();
    expect(aborts).toEqual([urlA]);
    expect(app.text("data")).toBe("bob");
    expect(app.text("loading")).toBe("false");

    // Switching back to q=a fetches (aborted q=a was never cached), then switching to q=b hits fresh staleTime cache (no new fetch).
    await app.click("set-a");
    await flush();
    expect(app.text("data")).toBe("ada-2");

    const beforeHit = requests.length;
    await app.click("set-b");
    await flush();
    expect(requests.length).toBe(beforeHit);
    expect(app.text("data")).toBe("bob");

    // Explicit refetch() bypasses staleTime cache.
    await app.click("refetch");
    await flush();
    expect(requests.length).toBe(beforeHit + 1);

    // Disabling the query prevents fetches even when input changes.
    const beforeDisable = requests.length;
    await app.click("disable");
    await app.click("set-c");
    await flush();
    expect(requests.length).toBe(beforeDisable);
    expect(app.text("fetching")).toBe("false");

    await app.unmount();
  });

  test("useFetcher runs concurrent non-navigating actions/queries and supports opt-out and scoped revalidation", async () => {
    const seenHeaders: Record<string, string>[] = [];

    function Page() {
      const f1 = useFetcher<{ id: string }>();
      const f2 = useFetcher<{ label: string }>();
      const nav = useNavigation();
      return (
        <div>
          <span data-testid="navigating">{String(nav.navigating)}</span>
          <span data-testid="f1">{f1.state}:{f1.data?.id ?? ""}:{f1.error ?? ""}</span>
          <span data-testid="f2">{f2.state}:{f2.data?.label ?? ""}</span>
          <button
            data-testid="submit-none"
            onClick={() => void f1.submit("tasks.toggle", { id: "1" }, { revalidate: false })}
          >
            Toggle No Reval
          </button>
          <button
            data-testid="submit-only"
            onClick={() => void f1.submit("tasks.toggle", { id: "2" }, { revalidate: ["tasks"] })}
          >
            Toggle Scoped
          </button>
          <button data-testid="load-q" onClick={() => void f2.load("labels.get", { id: "1" })}>
            Load
          </button>
          <button data-testid="reval-only" onClick={() => void nav.revalidate({ only: ["tasks"] })}>
            Reval Only
          </button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const hdrs = (init?.headers ?? {}) as Record<string, string>;
      seenHeaders.push(hdrs);
      if (url.startsWith("/_arc/query/")) {
        return new Response(JSON.stringify({ ok: true, data: { label: "Urgent" } }), {
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.startsWith("/_arc/action/")) {
        if (hdrs["X-Arc-Revalidate"] === "none") {
          return ndjson({ kind: "action", ok: true, data: { id: "1" } });
        }
        return ndjson(
          { kind: "action", ok: true, data: { id: "2" } },
          { kind: "init", url: "/tasks", chain: ["root", "tasks"], matches: [{ id: "tasks", data: {} }] }
        );
      }
      return ndjson({ kind: "init", url: "/tasks", chain: ["root", "tasks"], matches: [{ id: "tasks", data: {} }] });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ root: () => <Outlet />, tasks: Page })}
        initialPayload={{
          url: "/tasks",
          chain: ["root", "tasks"],
          matches: [
            { id: "root", data: {} },
            { id: "tasks", data: {} },
          ],
        }}
        fetchImpl={mockFetch}
      />
    );

    await app.click("submit-none");
    await flush();
    expect(seenHeaders[0]["X-Arc-Revalidate"]).toBe("none");
    expect(app.text("f1")).toBe("idle:1:");
    expect(app.text("navigating")).toBe("false");

    await app.click("submit-only");
    await flush();
    expect(seenHeaders[1]["X-Arc-Only"]).toBe("tasks");
    expect(app.text("f1")).toBe("idle:2:");

    await app.click("load-q");
    await flush();
    expect(app.text("f2")).toBe("idle:Urgent");

    await app.click("reval-only");
    await flush();
    expect(seenHeaders[3]["X-Arc-Only"]).toBe("tasks");

    await app.unmount();
  });

  test("SWR route cache serves fresh hits immediately, revalidates stale hits in background, and X-Arc-Clear-Cache purges all caches", async () => {
    let pageBFetches = 0;
    let queryFetches = 0;
    let now = 1_000;
    const origNow = Date.now;
    Date.now = () => now;

    function Root() {
      const logout = useAction("auth.logout");
      const q = useQuery<Record<string, never>, { who: string }>("me", {}, { staleTime: 60_000 });
      return (
        <div>
          <span data-testid="who">{q.data?.who ?? "none"}</span>
          <Link data-testid="go-a" to="/a">A</Link>
          <Link data-testid="go-b" to="/b">B</Link>
          <button data-testid="logout" onClick={() => void logout.submit({}, { revalidate: false })}>Logout</button>
          <Outlet />
        </div>
      );
    }
    function PageA() {
      const d = useLoaderData<{ v: string }>();
      return <span data-testid="content">A:{d.v}</span>;
    }
    function PageB() {
      const d = useLoaderData<{ v: string }>();
      return <span data-testid="content">B:{d.v}</span>;
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/_arc/query/me")) {
        queryFetches++;
        return new Response(JSON.stringify({ ok: true, data: { who: `user-${queryFetches}` } }), {
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url === "/_arc/action/auth.logout") {
        return new Response(JSON.stringify({ kind: "action", ok: true }) + "\n", {
          headers: {
            "Content-Type": "application/x-ndjson; charset=utf-8",
            "X-Arc-Clear-Cache": "1",
          },
        });
      }
      if (url === "/b") {
        pageBFetches++;
        return ndjson({
          kind: "init",
          url: "/b",
          chain: ["root", "b"],
          matches: [{ id: "b", data: { v: `b${pageBFetches}` } }],
        });
      }
      return ndjson({
        kind: "init",
        url: "/a",
        chain: ["root", "a"],
        matches: [{ id: "a", data: { v: "a-fresh" } }],
      });
    }) as typeof fetch;

    try {
      const app = await mount(
        <ArcProvider
          staleTime={5_000}
          gcTime={60_000}
          routes={defineRoutes({ root: Root, a: PageA, b: PageB })}
          initialPayload={{
            url: "/a",
            chain: ["root", "a"],
            matches: [
              { id: "root", data: {} },
              { id: "a", data: { v: "a0" } },
            ],
          }}
          fetchImpl={mockFetch}
        />
      );
      await flush();
      expect(app.text("who")).toBe("user-1");

      // 1. First visit to /b fetches (b1).
      await app.click("go-b");
      await flush();
      expect(app.text("content")).toBe("B:b1");
      expect(pageBFetches).toBe(1);

      // 2. Back to /a within staleTime (5s) -> instant cache hit (a0), no fetch.
      now += 1_000;
      await app.click("go-a");
      expect(app.text("content")).toBe("A:a0");

      // 3. Return to /b within staleTime -> instant fresh cache hit (b1), STILL 1 fetch!
      now += 1_000;
      await app.click("go-b");
      expect(app.text("content")).toBe("B:b1");
      expect(pageBFetches).toBe(1);

      // 4. Advance past staleTime (5s) but inside gcTime (60s) -> navigate to /a then /b -> SWR serves b1 then updates to b2!
      await app.click("go-a");
      now += 10_000;
      await app.click("go-b");
      await flush();
      expect(pageBFetches).toBe(2);
      expect(app.text("content")).toBe("B:b2");

      // 5. Logout returns X-Arc-Clear-Cache: 1 -> purges route SWR cache AND query cache!
      await app.click("logout");
      await flush();
      expect(queryFetches).toBe(2);
      expect(app.text("who")).toBe("user-2");
      await app.click("go-a");
      await flush();
      // /a was purged so it had to re-fetch "a-fresh" instead of returning cached "a0"!
      expect(app.text("content")).toBe("A:a-fresh");

      await app.unmount();
    } finally {
      Date.now = origNow;
    }
  });
});

describe("slice 3 router ergonomics", () => {
  test("buildHref, useHref, structured Link route/params/search, and useSearchParams work end-to-end", async () => {
    expect(buildHref("/{$}")).toBe("/");
    expect(buildHref("/projects/{id}/tasks", { id: "a/b" }, { status: "open", tag: ["go", "ts"], empty: null }, "top")).toBe(
      "/projects/a%2Fb/tasks?status=open&tag=go&tag=ts#top"
    );
    expect(buildHref("/files/{path...}", { path: "docs/my file.md" })).toBe("/files/docs/my%20file.md");
    expect(() => buildHref("/projects/{id}", {})).toThrow(/missing route param "id"/i);

    const fetched: string[] = [];
    function Page() {
      const href = useHref();
      const [sp, setSp] = useSearchParams();
      const nav = useNavigation();
      return (
        <div>
          <span data-testid="built">{href("tasks", { params: { id: "42" }, search: { tab: "done" } })}</span>
          <span data-testid="nav-meta">{nav.pathname}|{nav.search}|{nav.chain.join(",")}</span>
          <span data-testid="q">{sp.get("q") ?? "none"}</span>
          <Link data-testid="go-tasks" route="tasks" params={{ id: "99" }} search={{ sort: "asc" }}>
            Tasks
          </Link>
          <button
            data-testid="shallow-search"
            onClick={() => setSp({ q: "react" }, { shallow: true })}
          >
            Filter
          </button>
          <button
            data-testid="full-search"
            onClick={() => setSp((prev) => ({ q: (prev.get("q") ?? "") + "!" }))}
          >
            FullFilter
          </button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      fetched.push(url);
      return ndjson({ kind: "init", url, chain: ["page"], matches: [{ id: "page", data: {} }] });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ page: Page })}
        initialPayload={{
          url: "/projects/42/tasks?q=init",
          chain: ["page"],
          matches: [{ id: "page", data: {} }],
          patterns: { home: "/{$}", tasks: "/projects/{id}/tasks" },
        }}
        fetchImpl={mockFetch}
      />
    );

    expect(app.text("built")).toBe("/projects/42/tasks?tab=done");
    expect(app.text("nav-meta")).toBe("/projects/42/tasks|?q=init|page");
    expect(app.text("q")).toBe("init");
    expect(app.rootEl.querySelector('[data-testid="go-tasks"]')?.getAttribute("href")).toBe(
      "/projects/99/tasks?sort=asc"
    );

    // Shallow search update changes URL and useSearchParams WITHOUT fetching.
    await app.click("shallow-search");
    expect(fetched).toEqual([]);
    expect(app.text("q")).toBe("react");
    expect(app.text("nav-meta")).toBe("/projects/42/tasks|?q=react|page");

    // Non-shallow search update fetches the updated URL.
    await app.click("full-search");
    await flush();
    expect(fetched).toEqual(["/projects/42/tasks?q=react%21"]);
    expect(app.text("q")).toBe("react!");

    // Structured <Link route="tasks" ...> navigates to built href.
    await app.click("go-tasks");
    await flush();
    expect(fetched).toEqual(["/projects/42/tasks?q=react%21", "/projects/99/tasks?sort=asc"]);

    await app.unmount();
  });

  test("NavLink active/pending boundary matching, scroll restoration, and ViewTransition", async () => {
    const scrolls: [number, number][] = [];
    let viewTransitionCalls = 0;
    const origScrollTo = window.scrollTo;
    const origScrollY = Object.getOwnPropertyDescriptor(window, "scrollY");
    let currentScrollY = 240;
    window.scrollTo = ((x: number | ScrollToOptions, y?: number) => {
      if (typeof x === "number") {
        scrolls.push([x, y ?? 0]);
        currentScrollY = y ?? 0;
      }
    }) as typeof window.scrollTo;
    Object.defineProperty(window, "scrollY", { configurable: true, get: () => currentScrollY });
    const origVT = document.startViewTransition;
    document.startViewTransition = ((cb: () => void) => {
      viewTransitionCalls++;
      cb();
      return {} as ViewTransition;
    }) as typeof document.startViewTransition;

    function Layout() {
      return (
        <div>
          <NavLink
            data-testid="nav-proj"
            to="/projects"
            className={({ isActive, isPending }) => `a:${isActive},p:${isPending}`}
          >
            Projects
          </NavLink>
          <NavLink
            data-testid="nav-exact"
            to="/projects"
            end
            className={({ isActive }) => `exact:${isActive}`}
          >
            Exact
          </NavLink>
          <Link data-testid="go-other" to="/projects-old" viewTransition>
            Other
          </Link>
          <Link data-testid="go-noscroll" to="/projects/42" scroll={false}>
            NoScroll
          </Link>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      return ndjson({ kind: "init", url, chain: ["root", "leaf"], matches: [{ id: "leaf", data: {} }] });
    }) as typeof fetch;

    try {
      window.history.replaceState(null, "", "/projects/42");
      const app = await mount(
        <ArcProvider
          routes={defineRoutes({ root: Layout, leaf: () => null })}
          initialPayload={{
            url: "/projects/42",
            chain: ["root", "leaf"],
            matches: [
              { id: "root", data: {} },
              { id: "leaf", data: {} },
            ],
          }}
          fetchImpl={mockFetch}
        />
      );

      const navProj = app.rootEl.querySelector('[data-testid="nav-proj"]')!;
      const navExact = app.rootEl.querySelector('[data-testid="nav-exact"]')!;
      expect(navProj.className).toBe("a:true,p:false");
      expect(navProj.getAttribute("aria-current")).toBe("page");
      expect(navExact.className).toBe("exact:false");
      expect(navExact.getAttribute("aria-current")).toBeNull();

      // Push nav to /projects-old with viewTransition -> /projects prefix MUST NOT match /projects-old, scrolls to (0,0), invokes startViewTransition.
      await app.click("go-other");
      await flush();
      expect(navProj.className).toBe("a:false,p:false");
      expect(viewTransitionCalls).toBe(1);
      expect(scrolls[scrolls.length - 1]).toEqual([0, 0]);

      // Popstate back to initial entry restores saved scrollY (240)!
      window.history.replaceState(null, "", "/projects/42");
      await act(async () => {
        window.dispatchEvent(new Event("popstate"));
      });
      await flush();
      expect(scrolls[scrolls.length - 1]).toEqual([0, 240]);

      // scroll={false} does NOT call scrollTo(0, 0).
      const beforeNoScroll = scrolls.length;
      await app.click("go-noscroll");
      await flush();
      expect(scrolls.length).toBe(beforeNoScroll);

      await app.unmount();
    } finally {
      window.scrollTo = origScrollTo;
      if (origScrollY) Object.defineProperty(window, "scrollY", origScrollY);
      document.startViewTransition = origVT;
    }
  });

  test("useBlocker pauses/resets/proceeds navigation, useSnapshot restores state on popstate, and delayedPending avoids flicker", async () => {
    let releaseSlow!: () => void;
    let slowGate = new Promise<void>((r) => (releaseSlow = r));

    function Page() {
      const [dirty, setDirty] = useState(true);
      const [draft, setDraft] = useState("hello");
      const nav = useNavigation();
      const blocker = useBlocker(dirty, { blockUnload: false });
      useSnapshot("draft", draft, setDraft);

      return (
        <div>
          <span data-testid="url">{nav.url}</span>
          <span data-testid="draft">{draft}</span>
          <span data-testid="blocked">{blocker.state}:{blocker.nextUrl ?? "none"}</span>
          <span data-testid="delayed">{String(nav.delayedPending)}</span>
          <button data-testid="edit-draft" onClick={() => setDraft("edited")}>Edit</button>
          <button data-testid="edit-draft-b" onClick={() => setDraft("changed-on-b")}>EditB</button>
          <button data-testid="clean" onClick={() => setDirty(false)}>Clean</button>
          <button data-testid="proceed" onClick={() => blocker.proceed()}>Proceed</button>
          <button data-testid="reset" onClick={() => blocker.reset()}>Reset</button>
          <Link data-testid="go-b" to="/b">Go B</Link>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/b") {
        await slowGate;
      }
      return ndjson({ kind: "init", url, chain: ["page"], matches: [{ id: "page", data: {} }] });
    }) as typeof fetch;

    window.history.replaceState(null, "", "/a");
    const app = await mount(
      <ArcProvider
        pendingMs={20}
        pendingMinMs={20}
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/a", chain: ["page"], matches: [{ id: "page", data: {} }] }}
        fetchImpl={mockFetch}
      />
    );

    // 1. Dirty form blocks navigation; reset() cancels cleanly.
    await app.click("edit-draft");
    await app.click("go-b");
    expect(app.text("blocked")).toBe("blocked:/b");
    expect(app.text("url")).toBe("/a");

    await app.click("reset");
    expect(app.text("blocked")).toBe("unblocked:none");

    // 2. Click again -> proceed() starts slow nav -> delayedPending flips true after pendingMs.
    await app.click("go-b");
    expect(app.text("blocked")).toBe("blocked:/b");
    await app.click("proceed");
    expect(app.text("blocked")).toBe("unblocked:none");
    expect(app.text("delayed")).toBe("false");

    await act(async () => {
      await new Promise((r) => setTimeout(r, 35));
    });
    expect(app.text("delayed")).toBe("true");

    releaseSlow();
    await flush();
    expect(app.text("url")).toBe("/b");

    // 3. Modify draft on /b, then popstate back to initial /a entry -> useSnapshot restores "edited"!
    await app.click("edit-draft-b");
    expect(app.text("draft")).toBe("changed-on-b");
    await app.click("clean");
    await act(async () => {
      // Simulate navigating back to initial history entry ("initial" key).
      window.history.replaceState(null, "", "/a");
      window.dispatchEvent(new Event("popstate"));
    });
    await flush();
    expect(app.text("url")).toBe("/a");
    expect(app.text("draft")).toBe("edited");

    await app.unmount();
  });

  test("WhenVisible triggers scoped revalidate on intersection and usePoll polls non-overlapping while pausing when hidden", async () => {
    const onlyHeaders: string[] = [];
    let observerCb: ((entries: IntersectionObserverEntry[]) => void) | null = null;
    const origIO = globalThis.IntersectionObserver;
    class FakeIO {
      constructor(cb: (entries: IntersectionObserverEntry[]) => void) {
        observerCb = cb;
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    }
    globalThis.IntersectionObserver = FakeIO as unknown as typeof IntersectionObserver;

    let visState: DocumentVisibilityState = "visible";
    const origVis = Object.getOwnPropertyDescriptor(document, "visibilityState");
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => visState });

    function Page() {
      usePoll(25, { only: ["live"], pauseInBackground: true });
      return (
        <WhenVisible only="comments" fallback={<span data-testid="wv">loading</span>}>
          <span data-testid="wv">ready</span>
        </WhenVisible>
      );
    }

    const mockFetch = (async (_input: RequestInfo | URL, init?: RequestInit) => {
      const hdrs = (init?.headers ?? {}) as Record<string, string>;
      onlyHeaders.push(hdrs["X-Arc-Only"] ?? "");
      return ndjson({ kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }] });
    }) as typeof fetch;

    try {
      const app = await mount(
        <ArcProvider
          routes={defineRoutes({ page: Page })}
          initialPayload={{ url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }] }}
          fetchImpl={mockFetch}
        />
      );

      expect(app.text("wv")).toBe("loading");
      // Trigger viewport intersection -> fires X-Arc-Only: comments and renders children.
      await act(async () => {
        observerCb?.([{ isIntersecting: true } as IntersectionObserverEntry]);
      });
      await flush();
      expect(onlyHeaders).toContain("comments");
      expect(app.text("wv")).toBe("ready");

      // Wait for at least one poll tick -> fires X-Arc-Only: live.
      await act(async () => {
        await new Promise((r) => setTimeout(r, 40));
      });
      const liveBeforeHide = onlyHeaders.filter((h) => h === "live").length;
      expect(liveBeforeHide).toBeGreaterThanOrEqual(1);

      // Hide tab -> polling pauses.
      visState = "hidden";
      await act(async () => {
        document.dispatchEvent(new Event("visibilitychange"));
        await new Promise((r) => setTimeout(r, 50));
      });
      const liveWhileHidden = onlyHeaders.filter((h) => h === "live").length;
      expect(liveWhileHidden).toBe(liveBeforeHide);

      // Restore visibility -> resumes polling immediately.
      visState = "visible";
      await act(async () => {
        document.dispatchEvent(new Event("visibilitychange"));
      });
      await flush();
      expect(onlyHeaders.filter((h) => h === "live").length).toBeGreaterThan(liveWhileHidden);

      await app.unmount();
    } finally {
      globalThis.IntersectionObserver = origIO;
      if (origVis) Object.defineProperty(document, "visibilityState", origVis);
    }
  });
});

describe("slice 3 review regressions", () => {
  test("useQuery does not refetch/loop on dev 500 state updates; concurrent WhenVisible blocks both settle and failure keeps fallback; usePoll never aborts Link navigation", async () => {
    let queryCalls = 0;
    let releaseA!: () => void;
    let releaseB!: () => void;
    let releaseNav!: () => void;
    let navAborted = false;
    const observers: Array<(entries: IntersectionObserverEntry[]) => void> = [];
    const origIO = globalThis.IntersectionObserver;
    class MultiIO {
      constructor(cb: (entries: IntersectionObserverEntry[]) => void) {
        observers.push(cb);
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    }
    globalThis.IntersectionObserver = MultiIO as unknown as typeof IntersectionObserver;

    function Page() {
      const q = useQuery<{ q: string }, string[]>("broken", { q: "x" });
      const nav = useNavigation();
      usePoll(15, { only: ["live"], pauseInBackground: false });
      return (
        <div>
          <span data-testid="qerr">{q.error ?? "none"}</span>
          <span data-testid="url">{nav.url}</span>
          <Link data-testid="go-next" to="/next">Next</Link>
          <WhenVisible only="a" fallback={<span data-testid="wv-a">wait-a</span>}>
            <span data-testid="wv-a">ok-a</span>
          </WhenVisible>
          <WhenVisible only="b" fallback={<span data-testid="wv-b">wait-b</span>}>
            <span data-testid="wv-b">ok-b</span>
          </WhenVisible>
          <WhenVisible only="fail" fallback={<span data-testid="wv-fail">wait-fail</span>}>
            <span data-testid="wv-fail">ok-fail</span>
          </WhenVisible>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/_arc/query/broken")) {
        queryCalls++;
        return new Response(
          JSON.stringify({ ok: false, error: "boom", dev: { message: "boom", query: "broken" } }),
          { status: 500, headers: { "Content-Type": "application/json" } }
        );
      }
      const hdrs = (init?.headers ?? {}) as Record<string, string>;
      if (hdrs["X-Arc-Only"] === "a") {
        await new Promise<void>((r) => (releaseA = r));
        return ndjson({ kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }] });
      }
      if (hdrs["X-Arc-Only"] === "b") {
        await new Promise<void>((r) => (releaseB = r));
        return ndjson({ kind: "init", url: "/p", chain: ["page"], matches: [{ id: "page", data: {} }] });
      }
      if (hdrs["X-Arc-Only"] === "fail") {
        return new Response("server down", { status: 500 });
      }
      if (url === "/next") {
        init?.signal?.addEventListener("abort", () => {
          navAborted = true;
        });
        await new Promise<void>((r) => (releaseNav = r));
        return ndjson({ kind: "init", url: "/next", chain: ["page"], matches: [{ id: "page", data: {} }] });
      }
      return ndjson({ kind: "init", url, chain: ["page"], matches: [{ id: "page", data: {} }] });
    }) as typeof fetch;

    try {
      const app = await mount(
        <ArcProvider
          routes={defineRoutes({ page: Page })}
          initialPayload={{
            url: "/p",
            chain: ["page"],
            matches: [{ id: "page", data: {} }],
            dev: { timingMs: {}, viteOrigin: "", generation: "1" },
          }}
          fetchImpl={mockFetch}
        />
      );
      await flush();
      // Dev 500 updated ctx.state.error, which MUST NOT re-trigger useQuery.
      expect(app.text("qerr")).toBe("boom");
      expect(queryCalls).toBe(1);

      // Fire all three WhenVisible observers simultaneously; resolve B before A so out-of-order commits are tested.
      await act(async () => {
        for (const cb of observers) cb([{ isIntersecting: true } as IntersectionObserverEntry]);
      });
      await flush();
      // Failing WhenVisible must stay on fallback.
      expect(app.text("wv-fail")).toBe("wait-fail");

      releaseB();
      await flush();
      expect(app.text("wv-b")).toBe("ok-b");

      releaseA();
      await flush();
      expect(app.text("wv-a")).toBe("ok-a");

      // Start user navigation while usePoll ticks in background -> poll MUST NOT abort the Link navigation!
      await app.click("go-next");
      await act(async () => {
        await new Promise((r) => setTimeout(r, 40));
      });
      expect(navAborted).toBe(false);
      releaseNav();
      await flush();
      expect(app.text("url")).toBe("/next");

      await app.unmount();
    } finally {
      globalThis.IntersectionObserver = origIO;
    }
  });

  test("createTypedHooks handles Record<string, never> parameterless routes under strict tsc and rejects missing required params", async () => {
    type GenRoutes = { root: { app: string }; home: { ok: boolean }; tasks: { count: number } };
    type GenActions = { "tasks.create": { input: { title: string }; output: { id: number } } };
    type GenParams = {
      root: Record<string, never>;
      home: Record<string, never>;
      tasks: { id: string };
    };
    type GenPath = "/" | `/projects/${string}/tasks`;
    type GenQueries = { "tasks.search": { input: { q: string }; output: string[] } };

    const Typed = createTypedHooks<GenRoutes, GenActions, GenParams, GenPath, GenQueries>();
    // Untyped default TParams fallback must still accept optional params.
    const FallbackTyped = createTypedHooks<GenRoutes, GenActions>();

    let resolvedHome = "";
    let resolvedHomeSearch = "";
    let resolvedTasks = "";

    function TypeCheckPage() {
      const href = Typed.useHref();
      const fallbackHref = FallbackTyped.useHref();
      resolvedHome = href("home");
      resolvedHomeSearch = href("home", { search: { tab: "all" } });
      resolvedTasks = href("tasks", { params: { id: 42 }, hash: "list" });
      void fallbackHref("home");
      void fallbackHref("tasks", { params: { id: "7" } });

      // Compile-time negative checks verifying required params are enforced:
      const _verifyCompileErrors = () => {
        // @ts-expect-error missing required params for parameterized route
        href("tasks");
        // @ts-expect-error missing required params prop on typed Link
        return <Typed.Link route="tasks">bad</Typed.Link>;
      };
      void _verifyCompileErrors;

      return (
        <div>
          <Typed.Link data-testid="home-link" route="home" search={{ tab: "1" }}>Home</Typed.Link>
          <Typed.NavLink data-testid="home-nav" route="home" end>HomeNav</Typed.NavLink>
          <Typed.Link data-testid="tasks-link" route="tasks" params={{ id: 42 }}>Tasks</Typed.Link>
          <Typed.Link data-testid="to-link" to="/projects/9/tasks">RawTo</Typed.Link>
        </div>
      );
    }

    const app = await mount(
      <ArcProvider
        routes={defineRoutes({ home: TypeCheckPage })}
        initialPayload={{
          url: "/",
          chain: ["home"],
          matches: [{ id: "home", data: { ok: true } }],
          patterns: { root: "/", home: "/{$}", tasks: "/projects/{id}/tasks" },
        }}
      />
    );
    expect(resolvedHome).toBe("/");
    expect(resolvedHomeSearch).toBe("/?tab=all");
    expect(resolvedTasks).toBe("/projects/42/tasks#list");
    expect(app.rootEl.querySelector('[data-testid="home-link"]')?.getAttribute("href")).toBe("/?tab=1");
    expect(app.rootEl.querySelector('[data-testid="home-nav"]')?.getAttribute("href")).toBe("/");
    expect(app.rootEl.querySelector('[data-testid="tasks-link"]')?.getAttribute("href")).toBe("/projects/42/tasks");
    await app.unmount();
  });

  test("X-Arc-Clear-Cache invalidates in-flight queries, refreshes mounted useQuery without self-loop, and SWR respects newer actions + evicts on error", async () => {
    let queryCall = 0;
    let selfClearCalls = 0;
    let releaseStaleQuery!: () => void;
    let releaseSWR!: () => void;
    let pageCalls = 0;
    let pageCCalls = 0;

    function Page() {
      const data = useLoaderData<{ v: string }>("page");
      const q = useQuery<{ k: string }, string>("me", { k: "1" }, { staleTime: 60_000 });
      const selfClear = useQuery<undefined, string>("whoami", undefined, { staleTime: 60_000 });
      const actLogout = useAction<Record<string, never>, { ok: boolean }>("logout");
      const actSave = useAction<Record<string, never>, { ok: boolean }>("save");
      return (
        <div>
          <span data-testid="loader">{data.v}</span>
          <span data-testid="me">{q.data ?? "empty"}</span>
          <span data-testid="self">{selfClear.data ?? "empty"}</span>
          <Link data-testid="go-b" to="/b">B</Link>
          <Link data-testid="go-a" to="/a">A</Link>
          <Link data-testid="go-c" to="/c">C</Link>
          <button data-testid="logout" onClick={() => void actLogout.submit({}, { revalidate: false })}>Logout</button>
          <button data-testid="save" onClick={() => void actSave.submit({})}>Save</button>
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/_arc/query/me")) {
        queryCall++;
        if (queryCall === 1) {
          await new Promise<void>((r) => (releaseStaleQuery = r));
          return new Response(JSON.stringify({ ok: true, data: "alice" }), {
            headers: { "Content-Type": "application/json" },
          });
        }
        return new Response(JSON.stringify({ ok: true, data: "guest" }), {
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.startsWith("/_arc/query/whoami")) {
        selfClearCalls++;
        return new Response(JSON.stringify({ ok: true, data: `fresh-${selfClearCalls}` }), {
          headers: { "Content-Type": "application/json", "X-Arc-Clear-Cache": "1" },
        });
      }
      if (url === "/_arc/action/logout") {
        return new Response(JSON.stringify({ kind: "action", ok: true, data: { ok: true } }) + "\n", {
          headers: { "Content-Type": "application/x-ndjson", "X-Arc-Clear-Cache": "1" },
        });
      }
      if (url === "/_arc/action/save") {
        return ndjson(
          { kind: "action", ok: true, data: { ok: true } },
          { kind: "init", url: "/b", chain: ["page"], matches: [{ id: "page", data: { v: "saved-by-action" } }] }
        );
      }
      if (url === "/b") {
        pageCalls++;
        if (pageCalls === 1) {
          return ndjson({ kind: "init", url: "/b", chain: ["page"], matches: [{ id: "page", data: { v: "b-v1" } }] });
        }
        await new Promise<void>((r) => (releaseSWR = r));
        return ndjson({ kind: "init", url: "/b", chain: ["page"], matches: [{ id: "page", data: { v: "stale-swr" } }] });
      }
      if (url === "/c") {
        pageCCalls++;
        if (pageCCalls === 1) {
          return ndjson({ kind: "init", url: "/c", chain: ["page"], matches: [{ id: "page", data: { v: "c-v1" } }] });
        }
        if (pageCCalls === 2) {
          return new Response("upstream error", { status: 500 });
        }
        return ndjson({ kind: "init", url: "/c", chain: ["page"], matches: [{ id: "page", data: { v: "c-v3" } }] });
      }
      return ndjson({ kind: "init", url: "/a", chain: ["page"], matches: [{ id: "page", data: { v: "a-v1" } }] });
    }) as typeof fetch;

    const app = await mount(
      <ArcProvider
        staleTime={20}
        gcTime={60_000}
        routes={defineRoutes({ page: Page })}
        initialPayload={{ url: "/a", chain: ["page"], matches: [{ id: "page", data: { v: "a-v0" } }] }}
        fetchImpl={mockFetch}
      />
    );
    await flush();
    // whoami returned X-Arc-Clear-Cache: 1 itself -> MUST apply its fresh data without self-refetch looping!
    expect(selfClearCalls).toBe(1);
    expect(app.text("self")).toBe("fresh-1");

    // While query "me" #1 is still in-flight (or after logout), logout triggers X-Arc-Clear-Cache: 1:
    // mounted useQuery("me") aborts/refreshes to "guest", and stale query #1 resolving later cannot overwrite cache!
    await app.click("logout");
    releaseStaleQuery();
    await flush();
    expect(app.text("me")).toBe("guest");

    // SWR race test: visit /b (cached as b-v1), return to /a, wait past staleTime (20ms),
    // return to /b -> renders b-v1 immediately and launches slow background SWR.
    await app.click("go-b");
    await flush();
    expect(app.text("loader")).toBe("b-v1");
    await app.click("go-a");
    await flush();
    await act(async () => {
      await new Promise((r) => setTimeout(r, 30));
    });
    await app.click("go-b");
    await flush();
    expect(app.text("loader")).toBe("b-v1");

    // User submits action BEFORE slow background SWR resolves -> action commits "saved-by-action".
    await app.click("save");
    await flush();
    expect(app.text("loader")).toBe("saved-by-action");

    // Now release older background SWR -> MUST NOT overwrite "saved-by-action"!
    releaseSWR();
    await flush();
    expect(app.text("loader")).toBe("saved-by-action");

    // SWR error eviction test: visit /c (cached c-v1), leave, wait past staleTime, revisit /c
    // where background SWR returns 500 -> stale cache entry MUST be evicted so next visit fetches c-v3!
    await app.click("go-c");
    await flush();
    expect(app.text("loader")).toBe("c-v1");
    await app.click("go-a");
    await flush();
    await act(async () => {
      await new Promise((r) => setTimeout(r, 30));
    });
    await app.click("go-c");
    await flush();
    expect(pageCCalls).toBe(2);
    await app.click("go-a");
    await flush();
    await app.click("go-c");
    await flush();
    expect(pageCCalls).toBe(3);
    expect(app.text("loader")).toBe("c-v3");

    await app.unmount();
  });

  test("partial reload preserves active child routeError; multi-blocker + redirect bypass + auto-reset; chained setSearchParams; native #hash popstate; buildHref hardening", async () => {
    expect(buildHref("/{path...}", { path: "/evil.com" })).toBe("/evil.com");
    expect(() => buildHref("/projects/{id}", { id: "" })).toThrow();

    const scrolls: Array<[number, number]> = [];
    const origScrollTo = window.scrollTo;
    window.scrollTo = ((x: number, y: number) => {
      scrolls.push([x, y]);
    }) as typeof window.scrollTo;

    function Root() {
      const data = useLoaderData<{ n: number }>("root");
      const nav = useNavigation();
      const [sp, setSP] = useSearchParams();
      const [dirtyA, setDirtyA] = useState(true);
      const [dirtyB, setDirtyB] = useState(true);
      const b1 = useBlocker(dirtyA, { blockUnload: false });
      const b2 = useBlocker(dirtyB, { blockUnload: false });
      return (
        <div>
          <span data-testid="root-n">{data.n}</span>
          <span data-testid="url">{nav.url}</span>
          <span data-testid="sp">{sp.toString()}</span>
          <span data-testid="b1">{b1.state}</span>
          <span data-testid="b2">{b2.state}</span>
          <button data-testid="reval-root" onClick={() => void nav.revalidate({ only: ["root"] })}>RevalRoot</button>
          <button
            data-testid="chain-sp"
            onClick={() => {
              setSP((p) => {
                p.set("a", "1");
                return p;
              }, { shallow: true });
              setSP((p) => {
                p.set("b", "2");
                return p;
              }, { shallow: true });
            }}
          >
            ChainSP
          </button>
          <button data-testid="clean-a" onClick={() => setDirtyA(false)}>CleanA</button>
          <button data-testid="clean-b" onClick={() => setDirtyB(false)}>CleanB</button>
          <button data-testid="p1" onClick={() => b1.proceed()}>P1</button>
          <button data-testid="p2" onClick={() => b2.proceed()}>P2</button>
          <Link data-testid="go-redir" to="/go-redir">GoRedir</Link>
          <Link data-testid="go-hash-noscroll" to="/final#sec" scroll={false}>HashNoScroll</Link>
          <Outlet />
        </div>
      );
    }

    const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const hdrs = (init?.headers ?? {}) as Record<string, string>;
      if (hdrs["X-Arc-Only"] === "root") {
        return ndjson({
          kind: "init",
          url: "/err",
          chain: ["root", "child"],
          matches: [{ id: "root", data: { n: 2 } }],
        });
      }
      if (url === "/go-redir") {
        return ndjson({ kind: "redirect", location: "/final" });
      }
      return ndjson({
        kind: "init",
        url,
        chain: ["root", "child"],
        matches: [{ id: "root", data: { n: 3 } }, { id: "child", data: {} }],
      });
    }) as typeof fetch;

    try {
      window.history.replaceState(null, "", "/err");
      const app = await mount(
        <ArcProvider
          routes={defineRoutes({
            root: Root,
            child: {
              component: () => <span data-testid="child">ok</span>,
              error: ({ error }) => <span data-testid="child-err">{error.message}</span>,
            },
          })}
          initialPayload={{
            url: "/err",
            chain: ["root", "child"],
            matches: [{ id: "root", data: { n: 1 } }],
            error: { status: 404, message: "missing child", route: "child" },
          }}
          fetchImpl={mockFetch}
        />
      );

      // 1. Partial reload of "root" MUST preserve active child routeError.
      expect(app.text("child-err")).toBe("missing child");
      await app.click("reval-root");
      await flush();
      expect(app.text("root-n")).toBe("2");
      expect(app.text("child-err")).toBe("missing child");

      // 2. Native same-page #section popstate with null state MUST NOT yank scroll to saved "initial".
      const scrollsBeforeHash = scrolls.length;
      window.history.replaceState(null, "", "/err#section");
      await act(async () => {
        window.dispatchEvent(new Event("popstate"));
      });
      await flush();
      expect(scrolls.length).toBe(scrollsBeforeHash);

      // 3. Multi-blocker: b1 blocks first -> cleanA auto-resets b1; re-enable test via p1 -> b2 -> redirect!
      await app.click("go-redir");
      expect(app.text("b1")).toBe("blocked");
      expect(app.text("b2")).toBe("unblocked");
      await app.click("p1");
      // First blocker proceeded -> second blocker MUST still block!
      expect(app.text("b1")).toBe("unblocked");
      expect(app.text("b2")).toBe("blocked");
      await app.click("p2");
      await flush();
      // Server redirected /go-redir -> /final -> MUST NOT re-block!
      expect(app.text("url")).toBe("/final");
      expect(app.text("b1")).toBe("unblocked");
      expect(app.text("b2")).toBe("unblocked");

      // Auto-reset: trigger b1 again then clear dirtyA -> b1 resets to unblocked automatically.
      await app.click("go-redir");
      expect(app.text("b1")).toBe("blocked");
      await app.click("clean-a");
      expect(app.text("b1")).toBe("unblocked");
      await app.click("clean-b");

      // 4. Rapid chained shallow setSearchParams preserves both keys.
      await app.click("chain-sp");
      await flush();
      expect(app.text("sp")).toBe("a=1&b=2");

      // 5. scroll={false} is honored even when target has #sec.
      const beforeHashNoScroll = scrolls.length;
      await app.click("go-hash-noscroll");
      await flush();
      expect(scrolls.length).toBe(beforeHashNoScroll);

      await app.unmount();
    } finally {
      window.scrollTo = origScrollTo;
    }
  });
});
