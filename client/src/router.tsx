import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  startTransition,
} from "react";
import { DeferFrame, DeferStore, reviveData } from "./defer.js";

export interface RouteMatch {
  id: string;
  data: unknown;
}

/** A custom <meta> element rendered in <head>. */
export interface ArcHeadTag {
  name?: string;
  property?: string;
  content?: string;
}

/** A custom <link> element rendered in <head>. */
export interface ArcHeadLink {
  rel?: string;
  href?: string;
  type?: string;
  sizes?: string;
  media?: string;
  as?: string;
  crossOrigin?: string;
}

/** Document metadata resolved by the Go route chain. */
export interface ArcHead {
  title?: string;
  titleTemplate?: string;
  description?: string;
  canonical?: string;
  robots?: string;
  ogTitle?: string;
  ogDescription?: string;
  ogType?: string;
  ogUrl?: string;
  ogImage?: string;
  twitterCard?: string;
  lang?: string;
  dir?: string;
  htmlClass?: string;
  meta?: ArcHeadTag[];
  links?: ArcHeadLink[];
  jsonLd?: unknown;
}

/** Diagnostics the Go server adds to every route payload in dev mode only. */
export interface DevInfo {
  timingMs: Record<string, number>;
  viteOrigin: string;
  /** The `arc dev` build that served the payload. */
  generation?: string;
}

export interface InitPayload {
  url: string;
  chain: string[];
  matches: RouteMatch[];
  params?: Record<string, string>;
  /** Deterministic instance keys for layout routes in `chain`. */
  layoutKeys?: Record<string, string>;
  /** Metadata of each route in this payload that has arc.Meta. */
  heads?: Record<string, ArcHead>;
  title?: string;
  error?: ArcError;
  dev?: DevInfo;
}

/** A location in a Go source file with the lines around it. */
export interface SourceSnippet {
  file: string;
  line: number;
  first: number;
  lines: string[];
}

/**
 * A failed navigation, revalidation, or render. `source`, `location`, `stack`,
 * and `snippet` are present only when the Go server runs in dev mode.
 */
export interface ArcError {
  status?: number;
  message: string;
  route?: string;
  action?: string;
  source?: string;
  /** The line that panicked. */
  location?: string;
  stack?: string;
  snippet?: SourceSnippet;
}

/** Props passed to route error boundaries and `<ArcProvider errorFallback={...} />`. */
export interface RouteErrorProps {
  error: ArcError;
  reset: () => void;
}

/** Route configuration with a component and optional route-level error boundary. */
export interface RouteConfig {
  component: React.ComponentType;
  error?: React.ComponentType<RouteErrorProps>;
}

export type RouteEntry = React.ComponentType | RouteConfig;
export type RouteMap = Record<string, RouteEntry>;

export function defineRoutes<T extends RouteMap>(routes: T): T {
  return routes;
}

function resolveRouteEntry(entry: RouteEntry | undefined): {
  Component: React.ComponentType | null;
  ErrorComponent: React.ComponentType<RouteErrorProps> | null;
} {
  if (!entry) return { Component: null, ErrorComponent: null };
  if (typeof entry === "object" && "component" in entry) {
    return { Component: entry.component, ErrorComponent: entry.error ?? null };
  }
  return { Component: entry as React.ComponentType, ErrorComponent: null };
}

function resolveErrorOwner(chain: string[], routes: RouteMap, error: ArcError | null): string | null {
  if (!error?.route) return null;
  const idx = chain.indexOf(error.route);
  if (idx === -1) return null;
  for (let i = idx; i >= 0; i--) {
    if (resolveRouteEntry(routes[chain[i]]).ErrorComponent) {
      return chain[i];
    }
  }
  return chain[idx];
}

function hasAncestorErrorComponent(chain: string[], depth: number, routes: RouteMap): boolean {
  for (let i = depth - 1; i >= 0; i--) {
    if (resolveRouteEntry(routes[chain[i]]).ErrorComponent) return true;
  }
  return false;
}

function DefaultErrorFallback({ error, reset }: RouteErrorProps) {
  return (
    <div role="alert" data-arc-error-boundary="">
      <h1>{error.status ? `${error.status} Error` : "Something went wrong"}</h1>
      <p>{error.message}</p>
      <button type="button" onClick={reset}>
        Try again
      </button>
    </div>
  );
}

interface RouterState {
  url: string;
  chain: string[];
  dataByID: Record<string, unknown>;
  params: Record<string, string>;
  layoutKeys: Record<string, string>;
  navigating: boolean;
  pendingUrl: string | null;
  error: ArcError | null;
  /** Route-level loader error rendered inside the owning route's ErrorBoundary. */
  routeError: ArcError | null;
  /** The last `arc dev` build failure; cleared by the next successful rebuild. */
  buildError: string | null;
  dev?: DevInfo;
  /** Metadata per route, kept for layouts that soft navigation does not reload. */
  headByID: Record<string, ArcHead>;
  /** Increments each time the server sends new route data. */
  revision: number;
}

export type ActionResult<Out = unknown> = {
  ok: boolean;
  data?: Out;
  error?: string;
  fields?: Record<string, string>;
};

/** State exposed to descendants of `<Form>` via `useFormState()`. */
export interface FormState {
  pending: boolean;
  error: string | null;
  fieldErrors: Record<string, string>;
}

/** An in-flight server action tracked by `ArcProvider` for cross-component UI. */
export interface PendingAction {
  id: number;
  name: string;
  payload: unknown;
}

interface NavigateOptions {
  replace?: boolean;
}

export type PrefetchMode = "none" | "intent" | "render";

interface PrefetchCallbacks {
  onInit: (init: InitPayload, store: DeferStore) => void;
  onRedirect: (location: string) => void;
  onError: (err: ArcError, payload: InitPayload | undefined, store: DeferStore) => void;
  onDefer: (frame: DeferFrame, store: DeferStore) => void;
}

interface PrefetchEntry {
  url: string;
  loadedHeader: string;
  store: DeferStore;
  init?: InitPayload;
  redirect?: string;
  error?: ArcError;
  errorPayload?: InitPayload;
  fetchedAt: number;
  done: Promise<void>;
  abort: AbortController;
  attached: boolean;
  callbacks?: PrefetchCallbacks;
}

const PREFETCH_MAX_ENTRIES = 16;
const PREFETCH_TTL_MS = 30_000;
const PREFETCH_INTENT_DELAY_MS = 60;

function canPrefetchPath(to: string, currentUrl: string): string | null {
  if (!to || !to.startsWith("/") || to.startsWith("//") || to.startsWith("/\\")) return null;
  const hashIndex = to.indexOf("#");
  const path = hashIndex === -1 ? to : to.slice(0, hashIndex);
  if (!path || path === currentUrl) return null;
  if (typeof window !== "undefined" && window.location?.origin) {
    try {
      if (new URL(path, window.location.origin).origin !== window.location.origin) {
        return null;
      }
    } catch {
      return null;
    }
  }
  return path;
}

function isSaveDataEnabled(): boolean {
  if (typeof navigator === "undefined") return false;
  const conn = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  return conn?.saveData === true;
}

interface RouterContextValue {
  routes: RouteMap;
  errorFallback?: React.ComponentType<RouteErrorProps>;
  state: RouterState;
  depth: number;
  navigate: (to: string, opts?: NavigateOptions) => Promise<void>;
  prefetch: (to: string) => void;
  revalidate: () => Promise<void>;
  submitAction: <Out = unknown>(name: string, payload: unknown) => Promise<ActionResult<Out>>;
  subscribePendingActions: (listener: () => void) => () => void;
  getPendingActions: () => PendingAction[];
  setError: (error: ArcError | null) => void;
  /** Clears the shown request and build errors. */
  dismissErrors: () => void;
  fetch: typeof fetch;
}

const RouterContext = createContext<RouterContextValue | null>(null);
const defaultFormState: FormState = { pending: false, error: null, fieldErrors: {} };
const FormContext = createContext<FormState>(defaultFormState);

declare global {
  interface Window {
    __ARC_INIT__?: InitPayload;
    __ARC_DEFER__?: DeferFrame[];
    __ARC_PUSH__?: (frame: DeferFrame) => void;
  }
}

/** Changes to a recorded request. Times are performance.now() milliseconds. */
export interface DevTracePatch {
  start?: number;
  end?: number;
  status?: number;
  error?: string;
  result?: unknown;
  loaders?: Record<string, number>;
}

/** A request recorded by the dev tools. */
export interface DevTrace {
  readonly ended: boolean;
  update(patch: DevTracePatch): void;
  defer(frame: DeferFrame, at?: number): void;
}

export type DevTraceKind = "document" | "navigation" | "revalidate" | "action" | "prefetch";

/**
 * What `@yarlson/arc/devtools` registers when it loads. ArcProvider uses it
 * only while the Go server runs in dev mode. Not for application code.
 */
export interface DevToolsPlugin {
  /** Wraps the route tree: catches render errors and renders the panel and overlay. */
  Root: React.ComponentType<{ children: React.ReactNode }>;
  trace(kind: DevTraceKind, target: string, payload?: unknown): DevTrace;
  /** Hands a deferred frame to `deliver`, possibly later or changed, to test Suspense states. */
  deliverDefer(frame: DeferFrame, deliver: (frame: DeferFrame) => void): void;
}

let devToolsPlugin: DevToolsPlugin | null = null;
const devToolsListeners = new Set<() => void>();

/** Called by `@yarlson/arc/devtools` when it loads. Not for application code. */
export function registerDevTools(plugin: DevToolsPlugin): void {
  devToolsPlugin = plugin;
  for (const listener of devToolsListeners) listener();
}

function subscribeDevTools(listener: () => void): () => void {
  devToolsListeners.add(listener);
  return () => {
    devToolsListeners.delete(listener);
  };
}

function getDevTools(): DevToolsPlugin | null {
  return devToolsPlugin;
}

/** Merges route metadata along the chain; child routes override the fields they set. */
export function resolveHead(chain: string[], headByID: Record<string, ArcHead>): ArcHead {
  const head: ArcHead = {};
  let activeTemplate = "";
  const metaList: ArcHeadTag[] = [];
  const metaIndex = new Map<string, number>();
  const linksList: ArcHeadLink[] = [];

  for (const id of chain) {
    const next = headByID[id];
    if (!next) continue;
    if (next.title) {
      head.title = activeTemplate
        ? activeTemplate.replace("%s", () => next.title!)
        : next.title;
    }
    if (next.titleTemplate) {
      activeTemplate = next.titleTemplate;
      head.titleTemplate = next.titleTemplate;
    }
    if (next.description) head.description = next.description;
    if (next.canonical) head.canonical = next.canonical;
    if (next.robots) head.robots = next.robots;
    if (next.ogTitle) head.ogTitle = next.ogTitle;
    if (next.ogDescription) head.ogDescription = next.ogDescription;
    if (next.ogType) head.ogType = next.ogType;
    if (next.ogUrl) head.ogUrl = next.ogUrl;
    if (next.ogImage) head.ogImage = next.ogImage;
    if (next.twitterCard) head.twitterCard = next.twitterCard;
    if (next.lang) head.lang = next.lang;
    if (next.dir) head.dir = next.dir;
    if (next.htmlClass) head.htmlClass = next.htmlClass;
    if (next.meta?.length) {
      for (const tag of next.meta) {
        if (!tag.name && !tag.property) continue;
        const key = tag.name ? `name:${tag.name}` : `property:${tag.property}`;
        const existingIdx = metaIndex.get(key);
        if (existingIdx !== undefined) {
          metaList[existingIdx] = tag;
        } else {
          metaIndex.set(key, metaList.length);
          metaList.push(tag);
        }
      }
    }
    if (next.links?.length) {
      for (const link of next.links) {
        if (!link.rel || !link.href) continue;
        linksList.push(link);
      }
    }
    if (next.jsonLd !== undefined && next.jsonLd !== null) {
      head.jsonLd = next.jsonLd;
    }
  }
  if (metaList.length > 0) head.meta = metaList;
  if (linksList.length > 0) head.links = linksList;
  return head;
}

function splitClasses(raw?: string): string[] {
  return raw ? raw.trim().split(/\s+/).filter(Boolean) : [];
}

function setHeadTag(selector: string, create: () => HTMLElement, attr: string, value?: string): void {
  let el = document.head.querySelector(selector);
  if (!value) {
    el?.remove();
    return;
  }
  if (!el) {
    el = create();
    document.head.appendChild(el);
  }
  el.setAttribute(attr, value);
}

function metaTag(key: "name" | "property", value: string): () => HTMLElement {
  return () => {
    const el = document.createElement("meta");
    el.setAttribute(key, value);
    return el;
  };
}

/** Updates the <head> tags and <html> attributes that the Go shell renders, after a soft navigation. */
function applyHead(head: ArcHead, prevHead?: ArcHead): void {
  // An untitled page has no <title> on a full load either.
  document.title = head.title ?? "";

  const html = document.documentElement;
  if (head.lang) {
    html.setAttribute("lang", head.lang);
  } else if (prevHead?.lang) {
    html.setAttribute("lang", "en");
  }
  if (head.dir) {
    html.setAttribute("dir", head.dir);
  } else if (prevHead?.dir) {
    html.removeAttribute("dir");
  }
  const prevClasses = splitClasses(prevHead?.htmlClass);
  const nextClasses = splitClasses(head.htmlClass);
  const nextSet = new Set(nextClasses);
  for (const cls of prevClasses) {
    if (!nextSet.has(cls)) html.classList.remove(cls);
  }
  for (const cls of nextClasses) {
    html.classList.add(cls);
  }
  if (prevClasses.length > 0 && html.classList.length === 0) {
    html.removeAttribute("class");
  }

  for (const existing of document.head.querySelectorAll('[data-arc-head="1"]')) {
    existing.remove();
  }

  setHeadTag('meta[name="description"]', metaTag("name", "description"), "content", head.description);
  setHeadTag('meta[name="robots"]', metaTag("name", "robots"), "content", head.robots);
  setHeadTag(
    'link[rel="canonical"]',
    () => {
      const el = document.createElement("link");
      el.rel = "canonical";
      return el;
    },
    "href",
    head.canonical
  );
  setHeadTag('meta[property="og:title"]', metaTag("property", "og:title"), "content", head.ogTitle);
  setHeadTag('meta[property="og:description"]', metaTag("property", "og:description"), "content", head.ogDescription);
  setHeadTag('meta[property="og:type"]', metaTag("property", "og:type"), "content", head.ogType);
  setHeadTag('meta[property="og:url"]', metaTag("property", "og:url"), "content", head.ogUrl);
  setHeadTag('meta[property="og:image"]', metaTag("property", "og:image"), "content", head.ogImage);
  setHeadTag('meta[name="twitter:card"]', metaTag("name", "twitter:card"), "content", head.twitterCard);

  if (head.meta) {
    for (const tag of head.meta) {
      if (!tag.name && !tag.property) continue;
      const el = document.createElement("meta");
      el.setAttribute("data-arc-head", "1");
      if (tag.name) el.setAttribute("name", tag.name);
      if (tag.property) el.setAttribute("property", tag.property);
      el.setAttribute("content", tag.content ?? "");
      document.head.appendChild(el);
    }
  }
  if (head.links) {
    for (const link of head.links) {
      if (!link.rel || !link.href) continue;
      const el = document.createElement("link");
      el.setAttribute("data-arc-head", "1");
      el.setAttribute("rel", link.rel);
      el.setAttribute("href", link.href);
      if (link.type) el.setAttribute("type", link.type);
      if (link.sizes) el.setAttribute("sizes", link.sizes);
      if (link.media) el.setAttribute("media", link.media);
      if (link.as) el.setAttribute("as", link.as);
      if (link.crossOrigin) el.setAttribute("crossorigin", link.crossOrigin);
      document.head.appendChild(el);
    }
  }
  if (head.jsonLd !== undefined && head.jsonLd !== null) {
    const el = document.createElement("script");
    el.setAttribute("data-arc-head", "1");
    el.setAttribute("type", "application/ld+json");
    el.textContent = JSON.stringify(head.jsonLd);
    document.head.appendChild(el);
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
  const routeError = init.error?.route ? init.error : null;
  const layoutKeys = { ...(init.layoutKeys ?? {}) };
  if (routeError?.route) {
    const errIdx = init.chain.indexOf(routeError.route);
    if (errIdx !== -1) {
      for (let i = errIdx; i < init.chain.length; i++) {
        delete layoutKeys[init.chain[i]];
        delete dataByID[init.chain[i]];
      }
    }
  }
  return {
    url: init.url,
    chain: init.chain,
    dataByID,
    params: init.params ?? {},
    layoutKeys,
    navigating: false,
    pendingUrl: null,
    error: init.error ?? null,
    routeError,
    buildError: null,
    dev: init.dev,
    headByID: init.heads ?? {},
    revision: 0,
  };
}

/** Returns the element ID of a URL fragment; a malformed escape such as "100%" stays as written. */
function fragmentID(hash: string): string {
  try {
    return decodeURIComponent(hash.slice(1));
  } catch {
    return hash.slice(1);
  }
}

function deferError(frame: DeferFrame): ArcError | null {
  return !frame.ok && frame.dev ? { ...frame.dev } : null;
}

type HistoryUpdate = "push" | "replace" | "none";

function buildLoadedHeader(state: RouterState): string {
  const { chain, layoutKeys, routeError, dataByID } = state;
  if (chain.length <= 1) return "";
  let limit = chain.length - 1;
  if (routeError?.route) {
    const errIdx = chain.indexOf(routeError.route);
    if (errIdx !== -1 && errIdx < limit) {
      limit = errIdx;
    }
  }
  if (limit <= 0) return "";
  if (Object.keys(layoutKeys).length === 0) {
    // Legacy payloads without layoutKeys only reuse the root layout automatically.
    return Object.hasOwn(dataByID, chain[0]) ? chain[0] : "";
  }
  const tokens: string[] = [];
  for (let i = 0; i < limit; i++) {
    const id = chain[i];
    if (Object.hasOwn(layoutKeys, id) && Object.hasOwn(dataByID, id)) {
      const k = layoutKeys[id];
      tokens.push(k ? `${id}:${k}` : id);
    }
  }
  return tokens.join(",");
}

function isNDJSONResponse(res: Response): boolean {
  return (res.headers.get("content-type") ?? "").includes("application/x-ndjson");
}

async function responseError(res: Response): Promise<ArcError> {
  const text = (await res.text()).trim();
  return { status: res.status, message: text || res.statusText || `request failed with ${res.status}` };
}

function frameError(frame: Record<string, unknown>, status?: number): ArcError {
  const detail = (frame.error ?? {}) as Partial<ArcError>;
  return { ...detail, status: detail.status ?? status, message: detail.message ?? "request failed" };
}

const ARC_CONFIG_ERROR = Symbol("arc.configError");
type ConfigError = Error & { [ARC_CONFIG_ERROR]?: true };

function missingRouteError(id: string): Error {
  const err: ConfigError = new Error(
    `arc: route "${id}" has no component. Add it to defineRoutes({ ... }) in your client entry.`
  );
  err[ARC_CONFIG_ERROR] = true;
  return err;
}

interface RouteErrorBoundaryProps {
  resetKey: string;
  routeError: ArcError | null;
  Fallback: React.ComponentType<RouteErrorProps>;
  onReset: () => void;
  onRenderError?: (error: ArcError) => void;
  children: React.ReactNode;
}

interface RouteErrorBoundaryState {
  renderError: ArcError | null;
  rethrow: Error | null;
  resetKey: string;
}

/** Catches render errors and rejected Defer promises at each route level. */
class RouteErrorBoundary extends React.Component<
  RouteErrorBoundaryProps,
  RouteErrorBoundaryState
> {
  state: RouteErrorBoundaryState = {
    renderError: null,
    rethrow: null,
    resetKey: this.props.resetKey,
  };

  static getDerivedStateFromError(err: Error): Partial<RouteErrorBoundaryState> {
    if ((err as ConfigError)[ARC_CONFIG_ERROR]) {
      return { rethrow: err, renderError: null };
    }
    const deferErr = err as Error & { arc?: ArcError };
    const arcErr: ArcError = deferErr.arc
      ? { ...deferErr.arc }
      : { message: err.message || "Unexpected render error", stack: err.stack };
    return { renderError: arcErr, rethrow: null };
  }

  static getDerivedStateFromProps(
    props: RouteErrorBoundaryProps,
    state: RouteErrorBoundaryState
  ): Partial<RouteErrorBoundaryState> | null {
    if (props.resetKey !== state.resetKey) {
      return { renderError: null, rethrow: null, resetKey: props.resetKey };
    }
    return null;
  }

  componentDidCatch(error: Error, info: React.ErrorInfo): void {
    if ((error as ConfigError)[ARC_CONFIG_ERROR]) {
      return;
    }
    const deferErr = error as Error & { arc?: ArcError };
    const arcErr: ArcError = deferErr.arc
      ? { ...deferErr.arc }
      : { message: error.message || "Unexpected render error", stack: info.componentStack ?? error.stack };
    this.props.onRenderError?.(arcErr);
  }

  private handleReset = () => {
    this.props.onReset();
  };

  render(): React.ReactNode {
    if (this.state.rethrow) {
      throw this.state.rethrow;
    }
    const activeError = this.props.routeError ?? this.state.renderError;
    if (activeError) {
      const Fallback = this.props.Fallback;
      return <Fallback error={activeError} reset={this.handleReset} />;
    }
    return this.props.children;
  }
}

export function ArcProvider({
  routes,
  errorFallback,
  initialPayload,
  fetchImpl,
}: {
  routes: RouteMap;
  errorFallback?: React.ComponentType<RouteErrorProps>;
  initialPayload?: InitPayload;
  fetchImpl?: typeof fetch;
}) {
  const fetchFn = useMemo(() => fetchImpl ?? globalThis.fetch.bind(globalThis), [fetchImpl]);
  const initStoreRef = useRef<DeferStore | null>(null);
  if (!initStoreRef.current) {
    initStoreRef.current = new DeferStore();
  }
  const documentTraceRef = useRef<DevTrace | null>(null);
  // Deferred frames of the first page load that arrived before the dev tools loaded.
  const earlyFramesRef = useRef<{ frame: DeferFrame; at: number }[]>([]);
  const mountedAtRef = useRef(0);

  const [state, setState] = useState<RouterState>(() => {
    const init = initialPayload ?? window.__ARC_INIT__ ?? { url: "/", chain: [], matches: [] };
    const store = initStoreRef.current!;
    const buffered = window.__ARC_DEFER__?.splice(0) ?? [];
    let deferErr: ArcError | null = null;
    for (const f of buffered) {
      store.push(f);
      if (init.dev) earlyFramesRef.current.push({ frame: f, at: performance.now() });
      deferErr = deferErr ?? deferError(f);
    }
    const base = buildInitialState(init, store);
    return { ...base, error: base.error ?? deferErr };
  });

  const stateRef = useRef(state);
  stateRef.current = state;
  const appliedHeadRef = useRef<ArcHead | null>(null);
  if (appliedHeadRef.current === null) {
    appliedHeadRef.current = resolveHead(state.chain, state.headByID);
  }
  const navAbortRef = useRef<AbortController | null>(null);
  const navSeqRef = useRef(0);
  const updateSeqRef = useRef(0);
  const appliedUpdateSeqRef = useRef(0);

  const pendingActionsRef = useRef<PendingAction[]>([]);
  const pendingActionIDRef = useRef(1);
  const pendingListenersRef = useRef(new Set<() => void>());
  const subscribePendingActions = useCallback((listener: () => void) => {
    pendingListenersRef.current.add(listener);
    return () => {
      pendingListenersRef.current.delete(listener);
    };
  }, []);
  const getPendingActions = useCallback(() => pendingActionsRef.current, []);
  const notifyPendingActions = useCallback((next: PendingAction[]) => {
    pendingActionsRef.current = next;
    for (const listener of pendingListenersRef.current) listener();
  }, []);

  const registeredDevTools = useSyncExternalStore(subscribeDevTools, getDevTools, getDevTools);
  const devTools = state.dev ? registeredDevTools : null;
  const devToolsRef = useRef(devTools);
  devToolsRef.current = devTools;

  const setError = useCallback((error: ArcError | null) => {
    setState((prev) => ({ ...prev, error, navigating: false, pendingUrl: null }));
  }, []);

  const dismissErrors = useCallback(() => {
    setState((prev) => ({ ...prev, error: null, buildError: null }));
  }, []);

  const pushDefer = useCallback(
    (store: DeferStore, req: DevTrace | null, frame: DeferFrame) => {
      const deliver = (f: DeferFrame) => {
        store.push(f);
        req?.defer(f);
        const error = deferError(f);
        if (error) setError(error);
      };
      const tools = devToolsRef.current;
      if (tools) tools.deliverDefer(frame, deliver);
      else deliver(frame);
    },
    [setError]
  );

  const pendingHashRef = useRef("");
  useEffect(() => {
    const hash = pendingHashRef.current;
    if (!hash) return;
    pendingHashRef.current = "";
    document.getElementById(fragmentID(hash))?.scrollIntoView();
  }, [state.revision]);

  const trace = useCallback(
    (kind: DevTraceKind, target: string, payload?: unknown) =>
      devToolsRef.current?.trace(kind, target, payload) ?? null,
    []
  );

  // Record the first page load once the dev tools have loaded.
  useEffect(() => {
    const dev = stateRef.current.dev;
    if (!devTools || !dev || documentTraceRef.current) return;
    const req = devTools.trace("document", stateRef.current.url);
    req.update({ start: 0, end: mountedAtRef.current, status: 200, loaders: dev.timingMs });
    for (const { frame, at } of earlyFramesRef.current) req.defer(frame, at);
    earlyFramesRef.current = [];
    documentTraceRef.current = req;
  }, [devTools]);

  useEffect(() => {
    mountedAtRef.current = performance.now();
    const store = initStoreRef.current!;
    const pushInitial = (frame: DeferFrame) => {
      if (stateRef.current.dev && !documentTraceRef.current) {
        earlyFramesRef.current.push({ frame, at: performance.now() });
      }
      pushDefer(store, documentTraceRef.current, frame);
    };
    // Drain any frames buffered between initial render and effect commit.
    const lateBuffered = window.__ARC_DEFER__?.splice(0) ?? [];
    for (const f of lateBuffered) {
      pushInitial(f);
    }
    window.__ARC_PUSH__ = pushInitial;
    return () => {
      window.__ARC_PUSH__ = (frame: DeferFrame) => {
        window.__ARC_DEFER__ = window.__ARC_DEFER__ ?? [];
        window.__ARC_DEFER__.push(frame);
      };
    };
  }, [pushDefer]);

  const prefetchCacheRef = useRef<Map<string, PrefetchEntry>>(new Map());
  const clearPrefetchCache = useCallback(() => {
    for (const entry of prefetchCacheRef.current.values()) {
      if (!entry.attached) entry.abort.abort();
    }
    prefetchCacheRef.current.clear();
  }, []);
  useEffect(() => clearPrefetchCache, [clearPrefetchCache]);

  const applyInitFrame = useCallback(
    (
      frame: InitPayload,
      store: DeferStore,
      history: HistoryUpdate,
      hash = "",
      routeError: ArcError | null = null
    ) => {
      const reloaded = new Set((frame.matches ?? []).map((m) => m.id));
      const activeRouteError = routeError?.route ? routeError : null;
      const errIdx = activeRouteError?.route ? frame.chain.indexOf(activeRouteError.route) : -1;
      const mergeHeads = (prevHeadByID: Record<string, ArcHead>): Record<string, ArcHead> => {
        const next: Record<string, ArcHead> = {};
        for (let i = 0; i < frame.chain.length; i++) {
          if (errIdx !== -1 && i >= errIdx) break;
          const id = frame.chain[i];
          if (frame.heads !== undefined && id in frame.heads) {
            next[id] = frame.heads[id];
          } else if ((frame.heads === undefined || !reloaded.has(id)) && id in prevHeadByID) {
            next[id] = prevHeadByID[id];
          }
        }
        return next;
      };
      const prevHead = appliedHeadRef.current ?? resolveHead(stateRef.current.chain, stateRef.current.headByID);
      const headByID = mergeHeads(stateRef.current.headByID);
      if (frame.heads) {
        let nextHead = resolveHead(frame.chain, headByID);
        if (routeError && !nextHead.title && frame.title) {
          nextHead = { ...nextHead, title: frame.title };
        }
        applyHead(nextHead, prevHead);
        appliedHeadRef.current = nextHead;
      } else if (frame.title) {
        document.title = frame.title;
        appliedHeadRef.current = { ...prevHead, title: frame.title };
      }
      if (history !== "none" && typeof window !== "undefined" && window.history) {
        if (history === "replace") {
          window.history.replaceState(null, "", frame.url + hash);
        } else {
          window.history.pushState(null, "", frame.url + hash);
        }
        pendingHashRef.current = hash;
      }
      startTransition(() => {
        setState((prev) => {
          const active = new Set(frame.chain);
          const nextData: Record<string, unknown> = {};
          for (const id of frame.chain) {
            if (id in prev.dataByID) {
              nextData[id] = prev.dataByID[id];
            }
          }
          for (const m of frame.matches ?? []) {
            if (active.has(m.id)) {
              nextData[m.id] = reviveData(m.data, store);
            }
          }
          const nextLayoutKeys = { ...(frame.layoutKeys ?? {}) };
          if (errIdx !== -1) {
            for (let i = errIdx; i < frame.chain.length; i++) {
              delete nextData[frame.chain[i]];
              delete nextLayoutKeys[frame.chain[i]];
            }
          }
          return {
            url: frame.url,
            chain: frame.chain,
            dataByID: nextData,
            params: frame.params ?? {},
            layoutKeys: nextLayoutKeys,
            navigating: false,
            pendingUrl: null,
            error: routeError,
            routeError: activeRouteError,
            buildError: prev.buildError,
            dev: frame.dev ?? prev.dev,
            headByID: mergeHeads(prev.headByID),
            revision: prev.revision + 1,
          };
        });
      });
    },
    []
  );

  const prefetch = useCallback(
    (to: string) => {
      const path = canPrefetchPath(to, stateRef.current.url);
      if (!path) return;
      const loadedHeader = buildLoadedHeader(stateRef.current);
      const cache = prefetchCacheRef.current;
      const existing = cache.get(path);
      if (
        existing &&
        existing.loadedHeader === loadedHeader &&
        Date.now() - existing.fetchedAt < PREFETCH_TTL_MS
      ) {
        // Refresh insertion order for true LRU eviction.
        cache.delete(path);
        cache.set(path, existing);
        return;
      }
      if (existing) {
        if (!existing.attached) existing.abort.abort();
        cache.delete(path);
      }
      if (cache.size >= PREFETCH_MAX_ENTRIES) {
        const oldestKey = cache.keys().next().value;
        if (oldestKey !== undefined) {
          const oldest = cache.get(oldestKey);
          if (oldest && !oldest.attached) oldest.abort.abort();
          cache.delete(oldestKey);
        }
      }

      const controller = new AbortController();
      const store = new DeferStore();
      const headers: Record<string, string> = {
        Accept: "application/x-ndjson",
        "X-Arc-Prefetch": "1",
      };
      if (loadedHeader) {
        headers["X-Arc-Loaded"] = loadedHeader;
      }
      const req = trace("prefetch", path);

      const entry: PrefetchEntry = {
        url: path,
        loadedHeader,
        store,
        fetchedAt: Date.now(),
        done: Promise.resolve(),
        abort: controller,
        attached: false,
      };
      cache.set(path, entry);

      const deleteIfCurrent = () => {
        if (cache.get(path) === entry) cache.delete(path);
      };

      entry.done = (async () => {
        try {
          const res = await fetchFn(path, { headers, signal: controller.signal });
          if (controller.signal.aborted) return;
          req?.update({ status: res.status });
          if (!isNDJSONResponse(res)) {
            const error = await responseError(res);
            if (controller.signal.aborted) return;
            req?.update({ end: performance.now(), error: error.message });
            if (entry.callbacks) {
              entry.callbacks.onError(error, undefined, store);
            } else {
              deleteIfCurrent();
            }
            return;
          }
          await readNDJSON(res, (frame) => {
            if (controller.signal.aborted) return;
            if (frame.kind === "redirect" && typeof frame.location === "string") {
              entry.redirect = frame.location;
              req?.update({ end: performance.now(), result: { redirect: frame.location } });
              entry.callbacks?.onRedirect(frame.location);
              return;
            }
            if (frame.kind === "error") {
              const error = frameError(frame, res.status);
              const payload =
                Array.isArray(frame.chain) && typeof frame.url === "string"
                  ? (frame as unknown as InitPayload)
                  : undefined;
              entry.error = error;
              entry.errorPayload = payload;
              req?.update({ end: performance.now(), error: error.message });
              if (entry.callbacks) {
                entry.callbacks.onError(error, payload, store);
              } else if ((error.status ?? 500) >= 500) {
                // Do not cache transient 5xx failures across future clicks.
                deleteIfCurrent();
              }
              return;
            }
            if (frame.kind === "init") {
              const init = frame as unknown as InitPayload;
              entry.init = init;
              req?.update({ end: performance.now(), loaders: init.dev?.timingMs });
              entry.callbacks?.onInit(init, store);
              return;
            }
            if (frame.kind === "defer") {
              const deferFrame = frame as unknown as DeferFrame;
              if (entry.callbacks) {
                entry.callbacks.onDefer(deferFrame, store);
              } else {
                store.push(deferFrame);
                req?.defer(deferFrame);
              }
            }
          });
        } catch (err: unknown) {
          if ((err as { name?: string })?.name === "AbortError") {
            if (req && !req.ended) req.update({ end: performance.now(), error: "aborted" });
            deleteIfCurrent();
            return;
          }
          const message = err instanceof Error ? err.message : String(err);
          req?.update({ end: performance.now(), error: message });
          if (entry.callbacks) {
            entry.callbacks.onError({ message }, undefined, store);
          } else {
            deleteIfCurrent();
          }
        }
      })();
    },
    [fetchFn, trace]
  );

  const navigate = useCallback(
    async (
      to: string,
      opts?: NavigateOptions & { fromPopState?: boolean; revalidate?: boolean }
    ): Promise<void> => {
      navAbortRef.current?.abort();
      const isReval = Boolean(opts?.revalidate);
      let myNavSeq = navSeqRef.current;
      let myUpdateSeq = 0;
      if (isReval) {
        myUpdateSeq = ++updateSeqRef.current;
      } else {
        myNavSeq = ++navSeqRef.current;
        appliedUpdateSeqRef.current = 0;
      }
      let appliedReval = false;
      const controller = new AbortController();
      navAbortRef.current = controller;

      const canApply = () =>
        !controller.signal.aborted &&
        (!isReval || (myNavSeq === navSeqRef.current && myUpdateSeq >= appliedUpdateSeqRef.current));
      const markCommitted = () => {
        if (isReval) {
          appliedUpdateSeqRef.current = myUpdateSeq;
          appliedReval = true;
        } else {
          // Advance navSeq on commit as well so an action submitted on the old
          // page while this navigation was in flight cannot overwrite it.
          navSeqRef.current++;
          appliedUpdateSeqRef.current = 0;
        }
      };

      setState((prev) => ({
        ...prev,
        navigating: true,
        pendingUrl: isReval ? null : to,
      }));

      const headers: Record<string, string> = {
        Accept: "application/x-ndjson",
      };
      const loadedHeader = isReval ? "" : buildLoadedHeader(stateRef.current);
      if (loadedHeader) {
        headers["X-Arc-Loaded"] = loadedHeader;
      }
      const hashIndex = to.indexOf("#");
      const path = hashIndex === -1 ? to : to.slice(0, hashIndex);
      const hash = hashIndex === -1 ? "" : to.slice(hashIndex);
      const history: HistoryUpdate =
        opts?.fromPopState || isReval ? "none" : opts?.replace ? "replace" : "push";

      // Check bounded prefetch cache (supports both completed and in-flight prefetches).
      if (!isReval) {
        const cached = prefetchCacheRef.current.get(path);
        if (
          cached &&
          cached.loadedHeader === loadedHeader &&
          Date.now() - cached.fetchedAt < PREFETCH_TTL_MS
        ) {
          prefetchCacheRef.current.delete(path);
          cached.attached = true;
          const onAbort = () => cached.abort.abort();
          controller.signal.addEventListener("abort", onAbort, { once: true });
          try {
            if (cached.redirect) {
              void navigate(cached.redirect, { replace: true });
              return;
            }
            if (cached.error) {
              if (cached.errorPayload) {
                markCommitted();
                applyInitFrame(cached.errorPayload, cached.store, history, hash, cached.error);
              } else {
                setError(cached.error);
              }
              cached.callbacks = {
                onInit: () => {},
                onRedirect: () => {},
                onError: () => {},
                onDefer: (f, s) => {
                  if (!controller.signal.aborted) pushDefer(s, null, f);
                },
              };
              await cached.done;
              return;
            }
            if (cached.init) {
              markCommitted();
              applyInitFrame(cached.init, cached.store, history, hash);
              cached.callbacks = {
                onInit: () => {},
                onRedirect: () => {},
                onError: () => {},
                onDefer: (f, s) => {
                  if (!controller.signal.aborted) pushDefer(s, null, f);
                },
              };
              await cached.done;
              return;
            }
            // Still in flight: attach callbacks to stream without a second HTTP request.
            cached.callbacks = {
              onInit: (init, s) => {
                if (!controller.signal.aborted) {
                  markCommitted();
                  applyInitFrame(init, s, history, hash);
                }
              },
              onRedirect: (loc) => {
                if (!controller.signal.aborted) void navigate(loc, { replace: true });
              },
              onError: (error, payload, s) => {
                if (controller.signal.aborted) return;
                if (payload) {
                  markCommitted();
                  applyInitFrame(payload, s, history, hash, error);
                } else {
                  setError(error);
                }
              },
              onDefer: (f, s) => {
                if (!controller.signal.aborted) pushDefer(s, null, f);
              },
            };
            await cached.done;
            return;
          } finally {
            controller.signal.removeEventListener("abort", onAbort);
          }
        }
      }

      const req = trace(isReval ? "revalidate" : "navigation", to);
      const markAborted = () => {
        if (req && !req.ended) req.update({ end: performance.now(), error: "aborted" });
      };

      try {
        const res = await fetchFn(path, { headers, signal: controller.signal });
        if (controller.signal.aborted) {
          markAborted();
          return;
        }
        req?.update({ status: res.status });
        if (!isNDJSONResponse(res)) {
          const error = await responseError(res);
          req?.update({ end: performance.now(), error: error.message });
          if (canApply()) {
            if (isReval) appliedUpdateSeqRef.current = myUpdateSeq;
            setError(error);
          }
          return;
        }
        const navStore = new DeferStore();
        await readNDJSON(res, (frame) => {
          if (controller.signal.aborted) {
            markAborted();
            return;
          }
          if (frame.kind === "redirect" && typeof frame.location === "string") {
            req?.update({ end: performance.now(), result: { redirect: frame.location } });
            if (canApply()) {
              void navigate(frame.location, { replace: true });
            }
            return;
          }
          if (frame.kind === "error") {
            const error = frameError(frame, res.status);
            req?.update({ end: performance.now(), error: error.message });
            if (!canApply()) return;
            if (Array.isArray(frame.chain) && typeof frame.url === "string") {
              markCommitted();
              applyInitFrame(frame as unknown as InitPayload, navStore, history, hash, error);
            } else {
              if (isReval) appliedUpdateSeqRef.current = myUpdateSeq;
              setError(error);
            }
            return;
          }
          if (frame.kind === "init") {
            const init = frame as unknown as InitPayload;
            req?.update({ end: performance.now(), loaders: init.dev?.timingMs });
            if (!canApply()) return;
            markCommitted();
            applyInitFrame(init, navStore, history, hash);
            return;
          }
          if (frame.kind === "defer") {
            if (!isReval || (appliedReval && canApply())) {
              pushDefer(navStore, req, frame as unknown as DeferFrame);
            }
          }
        });
      } catch (err: unknown) {
        if ((err as { name?: string })?.name === "AbortError") {
          markAborted();
          return;
        }
        const message = err instanceof Error ? err.message : String(err);
        req?.update({ end: performance.now(), error: message });
        if (canApply()) {
          if (isReval) appliedUpdateSeqRef.current = myUpdateSeq;
          setError({ message });
        }
      }
    },
    [applyInitFrame, fetchFn, pushDefer, setError, trace]
  );

  const revalidate = useCallback(() => {
    clearPrefetchCache();
    return navigate(stateRef.current.url, { revalidate: true });
  }, [clearPrefetchCache, navigate]);

  // Under `arc dev`, reload loader data after each rebuild. A page that missed
  // the reload event (for example while offline) sees a newer generation on
  // connect. This runs without the dev tools, which only display build errors.
  const devMode = Boolean(state.dev);
  useEffect(() => {
    if (!devMode || typeof EventSource === "undefined") return;
    const events = new EventSource("/_arc/dev/events");
    events.onmessage = (e: MessageEvent<string>) => {
      const msg = JSON.parse(e.data) as { type: string; message?: string; generation?: string };
      if (msg.type === "error") {
        setState((prev) => ({ ...prev, buildError: msg.message ?? "build failed" }));
        return;
      }
      const shown = stateRef.current.dev?.generation;
      const newer = msg.type === "hello" && Boolean(shown && msg.generation && msg.generation !== shown);
      if (msg.type === "reload" || newer) {
        setState((prev) => ({ ...prev, buildError: null }));
        void revalidate();
      }
    };
    // A server without `arc dev` answers 404, which closes the stream for good.
    events.onerror = () => {
      if (events.readyState === EventSource.CLOSED) events.close();
    };
    return () => events.close();
  }, [devMode, revalidate]);

  useEffect(() => {
    const onPopState = () => {
      const url = window.location.pathname + window.location.search;
      // Back to the page on screen, or to another fragment of it: no request is
      // needed, but a navigation still pending must not replace the page later.
      if (url === stateRef.current.url) {
        navAbortRef.current?.abort();
        setState((prev) =>
          prev.navigating || prev.pendingUrl !== null
            ? { ...prev, navigating: false, pendingUrl: null }
            : prev
        );
        return;
      }
      void navigate(url, { fromPopState: true });
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [navigate]);

  const submitAction = useCallback(
    async <Out = unknown,>(name: string, payload: unknown): Promise<ActionResult<Out>> => {
      const isFormData = typeof FormData !== "undefined" && payload instanceof FormData;
      const isFormParams = payload instanceof URLSearchParams;
      const req = trace("action", name, payload);

      const actionID = pendingActionIDRef.current++;
      const myNavSeq = navSeqRef.current;
      const myUpdateSeq = ++updateSeqRef.current;
      let appliedRouteUpdate = false;
      const canApplyRouteUpdate = () =>
        myNavSeq === navSeqRef.current && myUpdateSeq >= appliedUpdateSeqRef.current;
      clearPrefetchCache();
      notifyPendingActions([...pendingActionsRef.current, { id: actionID, name, payload }]);

      const headers: Record<string, string> = {
        Accept: "application/x-ndjson",
        "X-Arc-Route": stateRef.current.url,
      };
      let body: BodyInit;
      if (isFormData) {
        // Let fetch set the multipart boundary Content-Type header.
        body = payload;
      } else if (isFormParams) {
        headers["Content-Type"] = "application/x-www-form-urlencoded; charset=utf-8";
        body = payload.toString();
      } else {
        headers["Content-Type"] = "application/json";
        body = JSON.stringify(payload ?? {});
      }

      try {
        const res = await fetchFn(`/_arc/action/${encodeURIComponent(name)}`, {
          method: "POST",
          headers,
          body,
        });
        req?.update({ status: res.status });

        if (!isNDJSONResponse(res)) {
          const text = (await res.text()).trim();
          const error = text || res.statusText || "action failed";
          req?.update({ end: performance.now(), error });
          return { ok: false, error };
        }

        const revalStore = new DeferStore();
        let actionResult: ActionResult<Out> = { ok: res.ok };
        let pendingRedirect: string | null = null;
        let sawInitOrRedirect = false;

        await readNDJSON(res, (frame) => {
          if (frame.kind === "action") {
            const fields =
              frame.fields && typeof frame.fields === "object" && !Array.isArray(frame.fields)
                ? (frame.fields as Record<string, string>)
                : undefined;
            actionResult = {
              ok: Boolean(frame.ok),
              data: frame.data as Out | undefined,
              error: typeof frame.error === "string" ? frame.error : undefined,
              fields,
            };
            req?.update({ end: performance.now(), result: frame.data, error: actionResult.error });
            if (frame.dev && canApplyRouteUpdate()) {
              appliedUpdateSeqRef.current = myUpdateSeq;
              setError({ ...(frame.dev as ArcError), status: res.status });
            }
            if (typeof frame.redirect === "string" && frame.redirect !== "") {
              pendingRedirect = frame.redirect;
            }
            return;
          }
          if (frame.kind === "redirect" && typeof frame.location === "string") {
            sawInitOrRedirect = true;
            if (canApplyRouteUpdate()) {
              appliedUpdateSeqRef.current = myUpdateSeq;
              appliedRouteUpdate = true;
              void navigate(frame.location, { replace: true });
            }
            return;
          }
          if (frame.kind === "error") {
            const error = frameError(frame, res.status >= 400 ? res.status : 500);
            if (Array.isArray(frame.chain) && typeof frame.url === "string") {
              sawInitOrRedirect = true;
              if (canApplyRouteUpdate()) {
                appliedUpdateSeqRef.current = myUpdateSeq;
                appliedRouteUpdate = true;
                const errPayload = frame as unknown as InitPayload;
                applyInitFrame(
                  errPayload,
                  revalStore,
                  errPayload.url !== stateRef.current.url ? "push" : "none",
                  "",
                  error
                );
              }
            } else if (canApplyRouteUpdate()) {
              appliedUpdateSeqRef.current = myUpdateSeq;
              setError(error);
            }
            return;
          }
          if (frame.kind === "init") {
            sawInitOrRedirect = true;
            if (canApplyRouteUpdate()) {
              appliedUpdateSeqRef.current = myUpdateSeq;
              appliedRouteUpdate = true;
              const init = frame as unknown as InitPayload;
              req?.update({ loaders: init.dev?.timingMs });
              applyInitFrame(init, revalStore, init.url !== stateRef.current.url ? "push" : "none");
            }
            return;
          }
          if (frame.kind === "defer") {
            if (appliedRouteUpdate && canApplyRouteUpdate()) {
              pushDefer(revalStore, req, frame as unknown as DeferFrame);
            }
          }
        });

        if (pendingRedirect && !sawInitOrRedirect && canApplyRouteUpdate()) {
          appliedUpdateSeqRef.current = myUpdateSeq;
          void navigate(pendingRedirect, { replace: true });
        }

        return actionResult;
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : String(err);
        req?.update({ end: performance.now(), error: message });
        return { ok: false, error: message };
      } finally {
        clearPrefetchCache();
        notifyPendingActions(pendingActionsRef.current.filter((a) => a.id !== actionID));
      }
    },
    [applyInitFrame, clearPrefetchCache, fetchFn, navigate, notifyPendingActions, pushDefer, setError, trace]
  );

  const rootID = state.chain[0];
  const rootEntry = rootID ? resolveRouteEntry(routes[rootID]) : { Component: null, ErrorComponent: null };
  const RootComp = rootEntry.Component;
  const DevRoot = devTools?.Root;
  if (rootID && !RootComp && !DevRoot) throw missingRouteError(rootID);

  const value: RouterContextValue = {
    routes,
    errorFallback,
    state,
    depth: 0,
    navigate,
    prefetch,
    revalidate,
    submitAction,
    subscribePendingActions,
    getPendingActions,
    setError,
    dismissErrors,
    fetch: fetchFn,
  };

  const errorOwner = resolveErrorOwner(state.chain, routes, state.routeError);
  const rootRouteError = rootID && errorOwner === rootID ? state.routeError : null;
  const RootFallback = rootEntry.ErrorComponent ?? errorFallback ?? DefaultErrorFallback;
  const resetKey = `${state.revision}:${state.url}`;
  const onRenderError = DevRoot ? setError : undefined;

  const rootTree = RootComp ? (
    <RouteErrorBoundary
      resetKey={resetKey}
      routeError={rootRouteError}
      Fallback={RootFallback}
      onReset={revalidate}
      onRenderError={onRenderError}
    >
      <RootComp />
    </RouteErrorBoundary>
  ) : null;

  if (!DevRoot) {
    return rootTree ? (
      <RouterContext.Provider value={value}>{rootTree}</RouterContext.Provider>
    ) : null;
  }

  return (
    <RouterContext.Provider value={value}>
      <DevRoot>{rootTree ?? <MissingRoute id={rootID} />}</DevRoot>
    </RouterContext.Provider>
  );
}

/** Throws the missing-route error inside the dev tools' error boundary. */
function MissingRoute({ id }: { id: string | undefined }): null {
  if (id) throw missingRouteError(id);
  return null;
}

/** Router internals for the dev tools. Not part of the public API. */
export function useRouterInternals(): RouterContextValue {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("arc dev tools must be rendered inside ArcProvider");
  return ctx;
}

export function Outlet() {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("Outlet must be rendered inside ArcProvider");
  const nextDepth = ctx.depth + 1;
  const nextID = ctx.state.chain[nextDepth];
  if (!nextID) return null;
  const entry = resolveRouteEntry(ctx.routes[nextID]);
  const Comp = entry.Component;
  const errorOwner = resolveErrorOwner(ctx.state.chain, ctx.routes, ctx.state.routeError);
  const routeError = errorOwner === nextID ? ctx.state.routeError : null;
  if (!Comp && !routeError) throw missingRouteError(nextID);

  const catchHere =
    Boolean(entry.ErrorComponent) || !hasAncestorErrorComponent(ctx.state.chain, nextDepth, ctx.routes);
  const Fallback = entry.ErrorComponent ?? ctx.errorFallback ?? DefaultErrorFallback;
  const resetKey = `${ctx.state.revision}:${ctx.state.url}`;
  const onRenderError = ctx.state.dev ? ctx.setError : undefined;

  const child = routeError ? (
    <Fallback error={routeError} reset={ctx.revalidate} />
  ) : catchHere ? (
    <RouteErrorBoundary
      resetKey={resetKey}
      routeError={null}
      Fallback={Fallback}
      onReset={ctx.revalidate}
      onRenderError={onRenderError}
    >
      {Comp ? <Comp /> : null}
    </RouteErrorBoundary>
  ) : Comp ? (
    <Comp />
  ) : null;

  return (
    <RouterContext.Provider value={{ ...ctx, depth: nextDepth }}>
      {child}
    </RouterContext.Provider>
  );
}

/**
 * Returns loader data for `routeID`, or for the route component that calls it
 * when `routeID` is omitted. `routeID` must be in the active route chain.
 */
export function useLoaderData<T = unknown>(routeID?: string): T {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useLoaderData must be called inside ArcProvider");
  const id = routeID ?? ctx.state.chain[ctx.depth];
  if (!ctx.state.chain.includes(id)) {
    throw new Error(
      `useLoaderData("${id}"): route is not in the active chain [${ctx.state.chain.join(", ")}]`
    );
  }
  return ctx.state.dataByID[id] as T;
}

/**
 * Returns the path parameters of the current URL, such as `{ id: "42" }` for
 * `/projects/{id}`. If `routeID` is given, it must be in the active route chain.
 */
export function useParams<T extends Record<string, string> = Record<string, string>>(routeID?: string): T {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useParams must be called inside ArcProvider");
  if (routeID !== undefined && !ctx.state.chain.includes(routeID)) {
    throw new Error(
      `useParams("${routeID}"): route is not in the active chain [${ctx.state.chain.join(", ")}]`
    );
  }
  return ctx.state.params as T;
}

export function useNavigation() {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useNavigation must be called inside ArcProvider");
  return {
    url: ctx.state.url,
    navigating: ctx.state.navigating,
    pendingUrl: ctx.state.pendingUrl,
    error: ctx.state.error,
    navigate: ctx.navigate,
    revalidate: ctx.revalidate,
  };
}

/** Returns a function that prefetches a same-origin route payload into the bounded prefetch cache. */
export function usePrefetch(): (to: string) => void {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("usePrefetch must be called inside ArcProvider");
  return ctx.prefetch;
}

/** Returns the currently in-flight actions for cross-component optimistic UI. */
export function usePendingActions(): PendingAction[] {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("usePendingActions must be called inside ArcProvider");
  return useSyncExternalStore(
    ctx.subscribePendingActions,
    ctx.getPendingActions,
    ctx.getPendingActions
  );
}

/** Returns submission state (`pending`, `error`, `fieldErrors`) for the nearest `<Form>`. */
export function useFormState(): FormState {
  return useContext(FormContext);
}

export function useAction<In = Record<string, unknown>, Out = unknown>(name: string) {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useAction must be called inside ArcProvider");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [data, setData] = useState<Out | undefined>(undefined);
  const inFlightRef = useRef(0);
  const seqRef = useRef(0);

  const reset = useCallback(() => {
    seqRef.current++;
    setError(null);
    setFieldErrors({});
    setData(undefined);
  }, []);

  const submit = useCallback(
    async (input: In | FormData) => {
      const seq = ++seqRef.current;
      inFlightRef.current++;
      setPending(true);
      setError(null);
      setFieldErrors({});
      try {
        const res = await ctx.submitAction<Out>(name, input);
        if (seq === seqRef.current) {
          if (!res.ok) {
            setError(res.error ?? "action failed");
            setFieldErrors(res.fields ?? {});
          } else {
            setError(null);
            setFieldErrors({});
            setData(res.data);
          }
        }
        return res;
      } finally {
        inFlightRef.current--;
        if (inFlightRef.current === 0) {
          setPending(false);
        }
      }
    },
    [ctx, name]
  );

  return { submit, pending, error, fieldErrors, data, reset };
}

export type ActionMap = Record<string, { input: unknown; output: unknown }>;

/** A path that matches `P`, optionally followed by a query string or fragment. */
export type ArcHref<P extends string> = P | `${P}?${string}` | `${P}#${string}`;

export type LinkProps = React.AnchorHTMLAttributes<HTMLAnchorElement> & {
  to: string;
  replace?: boolean;
  prefetch?: PrefetchMode;
};

export type FormProps<Out = unknown> = Omit<
  React.FormHTMLAttributes<HTMLFormElement>,
  "action"
> & {
  action: string;
  onResult?: (res: ActionResult<Out>) => void;
  resetOnSuccess?: boolean;
};

/**
 * Creates strongly typed route and action hooks bound to your generated
 * `ArcRoutes`, `ArcActions`, `ArcParams`, and `ArcPath` types from `arc.gen.ts`.
 */
export function createTypedHooks<
  TRoutes extends object,
  TActions extends { [K in keyof TActions]: { input: unknown; output: unknown } },
  TParams extends { [K in keyof TParams]: Record<string, string> } = Record<
    keyof TRoutes,
    Record<string, string>
  >,
  TPath extends string = string,
>() {
  return {
    useLoaderData<K extends keyof TRoutes & string>(routeID?: K): TRoutes[K] {
      return useLoaderData<TRoutes[K]>(routeID);
    },
    useAction<K extends keyof TActions & string>(name: K) {
      return useAction<TActions[K]["input"], TActions[K]["output"]>(name);
    },
    useParams<K extends keyof TParams & string>(routeID: K): TParams[K] {
      return useParams(routeID) as TParams[K];
    },
    usePrefetch(): (to: ArcHref<TPath>) => void {
      return usePrefetch() as (to: ArcHref<TPath>) => void;
    },
    Link: Link as (props: Omit<LinkProps, "to"> & { to: ArcHref<TPath> }) => React.ReactElement,
    Form: Form as <K extends keyof TActions & string>(
      props: Omit<FormProps<TActions[K]["output"]>, "action"> & { action: K }
    ) => React.ReactElement,
  };
}

export function Link({
  to,
  replace,
  prefetch = "none",
  onClick,
  onMouseEnter,
  onMouseLeave,
  onFocus,
  onBlur,
  children,
  ...rest
}: LinkProps) {
  const ctx = useContext(RouterContext);
  const prefetchFn = ctx?.prefetch;
  const anchorRef = useRef<HTMLAnchorElement | null>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const cancelIntent = useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const scheduleIntent = useCallback(() => {
    if (!prefetchFn || prefetch !== "intent") return;
    cancelIntent();
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      prefetchFn(to);
    }, PREFETCH_INTENT_DELAY_MS);
  }, [cancelIntent, prefetchFn, prefetch, to]);

  useEffect(() => cancelIntent, [cancelIntent]);

  useEffect(() => {
    if (!prefetchFn || prefetch !== "render" || isSaveDataEnabled()) return;
    const el = anchorRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        prefetchFn(to);
        observer.disconnect();
      }
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [prefetchFn, prefetch, to]);

  return (
    <a
      ref={anchorRef}
      href={to}
      {...rest}
      onMouseEnter={(e) => {
        onMouseEnter?.(e);
        scheduleIntent();
      }}
      onMouseLeave={(e) => {
        onMouseLeave?.(e);
        cancelIntent();
      }}
      onFocus={(e) => {
        onFocus?.(e);
        scheduleIntent();
      }}
      onBlur={(e) => {
        onBlur?.(e);
        cancelIntent();
      }}
      onClick={(e) => {
        cancelIntent();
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
        const hashIndex = to.indexOf("#");
        const path = hashIndex === -1 ? to : to.slice(0, hashIndex);
        // A fragment on the current page: let the browser scroll to it.
        if (hashIndex !== -1 && (path === "" || path === ctx.state.url)) return;
        e.preventDefault();
        void ctx.navigate(to, { replace });
      }}
    >
      {children}
    </a>
  );
}

function hasFileEntry(fd: FormData): boolean {
  if (typeof File === "undefined") return false;
  let found = false;
  fd.forEach((v) => {
    if (v instanceof File) found = true;
  });
  return found;
}

export function Form<Out = unknown>({
  action,
  onResult,
  resetOnSuccess,
  onSubmit,
  children,
  ...rest
}: FormProps<Out>) {
  const ctx = useContext(RouterContext);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const inFlightRef = useRef(0);
  const seqRef = useRef(0);

  const formState = useMemo<FormState>(
    () => ({ pending, error, fieldErrors }),
    [pending, error, fieldErrors]
  );

  return (
    <form
      method="POST"
      action={`/_arc/action/${encodeURIComponent(action)}`}
      {...rest}
      onSubmit={(e) => {
        onSubmit?.(e);
        if (e.defaultPrevented || !ctx) return;
        e.preventDefault();
        const formEl = e.currentTarget;
        const fd = new FormData(formEl);
        let payload: FormData | URLSearchParams;
        if (rest.encType === "multipart/form-data" || hasFileEntry(fd)) {
          payload = fd;
        } else {
          const params = new URLSearchParams();
          fd.forEach((v, k) => {
            if (typeof v === "string") {
              params.append(k, v);
            }
          });
          payload = params;
        }
        const seq = ++seqRef.current;
        inFlightRef.current++;
        setPending(true);
        setError(null);
        setFieldErrors({});
        void ctx
          .submitAction<Out>(action, payload)
          .then((res) => {
            if (seq === seqRef.current) {
              if (res.ok) {
                setError(null);
                setFieldErrors({});
                if (resetOnSuccess) formEl.reset();
              } else {
                setError(res.error ?? "action failed");
                setFieldErrors(res.fields ?? {});
              }
            }
            onResult?.(res);
          })
          .finally(() => {
            inFlightRef.current--;
            if (inFlightRef.current === 0) {
              setPending(false);
            }
          });
      }}
    >
      <FormContext.Provider value={formState}>{children}</FormContext.Provider>
    </form>
  );
}
