import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  startTransition,
} from "react";
import { DeferFrame, DeferStore, reviveData } from "./defer.js";

export interface RouteMatch {
  id: string;
  data: unknown;
}

export interface InitPayload {
  url: string;
  chain: string[];
  matches: RouteMatch[];
  title?: string;
}

export type RouteMap = Record<string, React.ComponentType>;

export function defineRoutes<T extends RouteMap>(routes: T): T {
  return routes;
}

interface RouterState {
  url: string;
  chain: string[];
  dataByID: Record<string, unknown>;
  navigating: boolean;
}

interface RouterContextValue {
  routes: RouteMap;
  state: RouterState;
  depth: number;
  navigate: (to: string, opts?: { replace?: boolean }) => Promise<void>;
  submitAction: <Out = unknown>(
    name: string,
    payload: unknown
  ) => Promise<{ ok: boolean; data?: Out; error?: string }>;
}

const RouterContext = createContext<RouterContextValue | null>(null);

declare global {
  interface Window {
    __ARC_INIT__?: InitPayload;
    __ARC_DEFER__?: DeferFrame[];
    __ARC_PUSH__?: (frame: DeferFrame) => void;
  }
}

async function readNDJSON(
  res: Response,
  onFrame: (frame: Record<string, unknown>) => void
): Promise<void> {
  if (!res.body) {
    const text = await res.text();
    for (const line of text.split("\n")) {
      const trimmed = line.trim();
      if (trimmed) onFrame(JSON.parse(trimmed));
    }
    return;
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf = "";
  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += value;
    while (true) {
      const nl = buf.indexOf("\n");
      if (nl === -1) break;
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (line) onFrame(JSON.parse(line));
    }
  }
  const tail = buf.trim();
  if (tail) onFrame(JSON.parse(tail));
}

function buildInitialState(init: InitPayload, store: DeferStore): RouterState {
  const dataByID: Record<string, unknown> = {};
  for (const m of init.matches) {
    dataByID[m.id] = reviveData(m.data, store);
  }
  return {
    url: init.url,
    chain: init.chain,
    dataByID,
    navigating: false,
  };
}

function commonParentSegments(chain: string[]): string[] {
  // Only reuse the root layout automatically; parameterized intermediate layouts
  // always reload on navigation to avoid serving stale data when params change.
  return chain.length > 1 ? [chain[0]] : [];
}

function isNDJSONResponse(res: Response): boolean {
  return (res.headers.get("content-type") ?? "").includes("application/x-ndjson");
}

export function ArcProvider({
  routes,
  initialPayload,
  fetchImpl,
}: {
  routes: RouteMap;
  initialPayload?: InitPayload;
  fetchImpl?: typeof fetch;
}) {
  const fetchFn = fetchImpl ?? globalThis.fetch.bind(globalThis);
  const initStoreRef = useRef<DeferStore | null>(null);
  if (!initStoreRef.current) {
    initStoreRef.current = new DeferStore();
  }

  const [state, setState] = useState<RouterState>(() => {
    const init = initialPayload ?? window.__ARC_INIT__ ?? { url: "/", chain: [], matches: [] };
    const store = initStoreRef.current!;
    const buffered = window.__ARC_DEFER__?.splice(0) ?? [];
    for (const f of buffered) {
      store.push(f);
    }
    return buildInitialState(init, store);
  });

  const stateRef = useRef(state);
  stateRef.current = state;
  const navAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    const store = initStoreRef.current!;
    // Drain any frames buffered between initial render and effect commit.
    const lateBuffered = window.__ARC_DEFER__?.splice(0) ?? [];
    for (const f of lateBuffered) {
      store.push(f);
    }
    window.__ARC_PUSH__ = (frame: DeferFrame) => store.push(frame);
    return () => {
      window.__ARC_PUSH__ = (frame: DeferFrame) => {
        window.__ARC_DEFER__ = window.__ARC_DEFER__ ?? [];
        window.__ARC_DEFER__.push(frame);
      };
    };
  }, []);

  const applyInitFrame = useCallback(
    (frame: InitPayload, store: DeferStore, pushHistory: boolean, replaceHistory: boolean) => {
      if (frame.title) {
        document.title = frame.title;
      }
      if (pushHistory && typeof window !== "undefined" && window.history) {
        if (replaceHistory) {
          window.history.replaceState(null, "", frame.url);
        } else {
          window.history.pushState(null, "", frame.url);
        }
      }
      startTransition(() => {
        setState((prev) => {
          const nextData: Record<string, unknown> = { ...prev.dataByID };
          for (const m of frame.matches) {
            nextData[m.id] = reviveData(m.data, store);
          }
          return {
            url: frame.url,
            chain: frame.chain,
            dataByID: nextData,
            navigating: false,
          };
        });
      });
    },
    []
  );

  const navigate = useCallback(
    async (to: string, opts?: { replace?: boolean; fromPopState?: boolean }) => {
      navAbortRef.current?.abort();
      const controller = new AbortController();
      navAbortRef.current = controller;

      setState((prev) => ({ ...prev, navigating: true }));

      const loaded = commonParentSegments(stateRef.current.chain);
      const headers: Record<string, string> = {
        Accept: "application/x-ndjson",
      };
      if (loaded.length > 0) {
        headers["X-Arc-Loaded"] = loaded.join(",");
      }

      try {
        const res = await fetchFn(to, { headers, signal: controller.signal });
        if (controller.signal.aborted) return;
        if (!isNDJSONResponse(res)) {
          setState((prev) => ({ ...prev, navigating: false }));
          return;
        }
        const navStore = new DeferStore();
        await readNDJSON(res, (frame) => {
          if (controller.signal.aborted) return;
          if (frame.kind === "redirect" && typeof frame.location === "string") {
            void navigate(frame.location, { replace: true });
            return;
          }
          if (frame.kind === "init") {
            applyInitFrame(
              frame as unknown as InitPayload,
              navStore,
              !opts?.fromPopState,
              Boolean(opts?.replace)
            );
            return;
          }
          if (frame.kind === "defer") {
            navStore.push(frame as unknown as DeferFrame);
          }
        });
      } catch (err: unknown) {
        if ((err as { name?: string })?.name === "AbortError") return;
        setState((prev) => ({ ...prev, navigating: false }));
      }
    },
    [applyInitFrame, fetchFn]
  );

  useEffect(() => {
    const onPopState = () => {
      void navigate(window.location.pathname + window.location.search, {
        fromPopState: true,
      });
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [navigate]);

  const submitAction = useCallback(
    async <Out = unknown,>(
      name: string,
      payload: unknown
    ): Promise<{ ok: boolean; data?: Out; error?: string }> => {
      const isFormBody = payload instanceof URLSearchParams;
      const res = await fetchFn(`/_arc/action/${encodeURIComponent(name)}`, {
        method: "POST",
        headers: {
          "Content-Type": isFormBody
            ? "application/x-www-form-urlencoded; charset=utf-8"
            : "application/json",
          Accept: "application/x-ndjson",
          "X-Arc-Route": stateRef.current.url,
        },
        body: isFormBody ? payload.toString() : JSON.stringify(payload ?? {}),
      });

      if (!isNDJSONResponse(res)) {
        const text = (await res.text()).trim();
        return { ok: false, error: text || res.statusText || "action failed" };
      }

      const revalStore = new DeferStore();
      let actionResult: { ok: boolean; data?: Out; error?: string } = { ok: res.ok };
      let pendingRedirect: string | null = null;
      let sawInitOrRedirect = false;

      await readNDJSON(res, (frame) => {
        if (frame.kind === "action") {
          actionResult = {
            ok: Boolean(frame.ok),
            data: frame.data as Out | undefined,
            error: typeof frame.error === "string" ? frame.error : undefined,
          };
          if (typeof frame.redirect === "string" && frame.redirect !== "") {
            pendingRedirect = frame.redirect;
          }
          return;
        }
        if (frame.kind === "redirect" && typeof frame.location === "string") {
          sawInitOrRedirect = true;
          void navigate(frame.location, { replace: true });
          return;
        }
        if (frame.kind === "init") {
          sawInitOrRedirect = true;
          applyInitFrame(
            frame as unknown as InitPayload,
            revalStore,
            frame.url !== stateRef.current.url,
            false
          );
          return;
        }
        if (frame.kind === "defer") {
          revalStore.push(frame as unknown as DeferFrame);
        }
      });

      if (pendingRedirect && !sawInitOrRedirect) {
        void navigate(pendingRedirect, { replace: true });
      }

      return actionResult;
    },
    [applyInitFrame, fetchFn, navigate]
  );

  const rootID = state.chain[0];
  const RootComp = rootID ? routes[rootID] : null;
  if (!RootComp) return null;

  return (
    <RouterContext.Provider value={{ routes, state, depth: 0, navigate, submitAction }}>
      <RootComp />
    </RouterContext.Provider>
  );
}

export function Outlet() {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("Outlet must be rendered inside ArcProvider");
  const nextDepth = ctx.depth + 1;
  const nextID = ctx.state.chain[nextDepth];
  if (!nextID) return null;
  const Comp = ctx.routes[nextID];
  if (!Comp) return null;
  return (
    <RouterContext.Provider value={{ ...ctx, depth: nextDepth }}>
      <Comp />
    </RouterContext.Provider>
  );
}

export function useLoaderData<T = unknown>(): T {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useLoaderData must be called inside ArcProvider");
  const routeID = ctx.state.chain[ctx.depth];
  return ctx.state.dataByID[routeID] as T;
}

export function useNavigation() {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useNavigation must be called inside ArcProvider");
  return {
    url: ctx.state.url,
    navigating: ctx.state.navigating,
    navigate: ctx.navigate,
  };
}

export function useAction<In = Record<string, unknown>, Out = unknown>(name: string) {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useAction must be called inside ArcProvider");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [data, setData] = useState<Out | undefined>(undefined);

  const submit = useCallback(
    async (input: In) => {
      setPending(true);
      setError(null);
      try {
        const res = await ctx.submitAction<Out>(name, input);
        if (!res.ok) {
          setError(res.error ?? "action failed");
        } else {
          setData(res.data);
        }
        return res;
      } finally {
        setPending(false);
      }
    },
    [ctx, name]
  );

  return { submit, pending, error, data };
}

export type ActionMap = Record<string, { input: unknown; output: unknown }>;

/**
 * Creates strongly typed route and action hooks bound to your generated
 * `ArcRoutes` and `ArcActions` interfaces from `arc.gen.ts`.
 */
export function createTypedHooks<
  TRoutes extends object,
  TActions extends { [K in keyof TActions]: { input: unknown; output: unknown } },
>() {
  return {
    useLoaderData<K extends keyof TRoutes>(_routeID?: K): TRoutes[K] {
      return useLoaderData<TRoutes[K]>();
    },
    useAction<K extends keyof TActions & string>(name: K) {
      return useAction<TActions[K]["input"], TActions[K]["output"]>(name);
    },
  };
}

export function Link({
  to,
  replace,
  onClick,
  children,
  ...rest
}: React.AnchorHTMLAttributes<HTMLAnchorElement> & { to: string; replace?: boolean }) {
  const ctx = useContext(RouterContext);
  return (
    <a
      href={to}
      {...rest}
      onClick={(e) => {
        onClick?.(e);
        if (
          e.defaultPrevented ||
          e.metaKey ||
          e.ctrlKey ||
          e.shiftKey ||
          e.altKey ||
          e.button !== 0 ||
          !ctx
        ) {
          return;
        }
        e.preventDefault();
        void ctx.navigate(to, { replace });
      }}
    >
      {children}
    </a>
  );
}

export function Form({
  action,
  onResult,
  onSubmit,
  children,
  ...rest
}: Omit<React.FormHTMLAttributes<HTMLFormElement>, "action"> & {
  action: string;
  onResult?: (res: { ok: boolean; data?: unknown; error?: string }) => void;
}) {
  const ctx = useContext(RouterContext);
  return (
    <form
      method="POST"
      action={`/_arc/action/${encodeURIComponent(action)}`}
      {...rest}
      onSubmit={(e) => {
        onSubmit?.(e);
        if (e.defaultPrevented || !ctx) return;
        e.preventDefault();
        const fd = new FormData(e.currentTarget);
        const params = new URLSearchParams();
        fd.forEach((v, k) => {
          if (typeof v === "string") {
            params.append(k, v);
          }
        });
        void ctx.submitAction(action, params).then((res) => {
          onResult?.(res);
        });
      }}
    >
      {children}
    </form>
  );
}
