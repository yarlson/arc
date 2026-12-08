import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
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
  /** Page route ID to Go pattern map, emitted on initial HTML load only. */
  patterns?: Record<string, string>;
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
  query?: string;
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
  hash: string;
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

/** Options for submitting a server action via `useAction`, `<Form>`, or `useFetcher`. */
export interface ActionSubmitOptions {
  /** Pass `false` to skip revalidation, or a list of route IDs to revalidate selectively. */
  revalidate?: boolean | string[];
}

/** Options for `useNavigation().revalidate(...)`. */
export interface RevalidateOptions {
  /** Reload only the specified route IDs in the active chain. */
  only?: string[];
}

/** Options for `useQuery(...)`. */
export interface QueryOptions {
  /** When false, `useQuery` does not fetch automatically. Default: true. */
  enabled?: boolean;
  /** Milliseconds a cached query result is considered fresh. Default: 0. */
  staleTime?: number;
}

/** Result returned by `useQuery(...)`. */
export interface QueryResult<Out = unknown> {
  data: Out | undefined;
  error: string | null;
  fields: Record<string, string>;
  loading: boolean;
  fetching: boolean;
  refetch: () => Promise<Out | undefined>;
}

/** Result returned by `useFetcher(...)`. */
export interface FetcherResult<Out = unknown> {
  state: "idle" | "submitting" | "loading";
  data: Out | undefined;
  error: string | null;
  fieldErrors: Record<string, string>;
  submit: (name: string, input?: unknown, opts?: ActionSubmitOptions) => Promise<ActionResult<Out>>;
  load: <QOut = Out>(name: string, input?: unknown, opts?: { staleTime?: number }) => Promise<QOut | undefined>;
  reset: () => void;
}

interface InternalQueryResult<Out = unknown> {
  ok: boolean;
  data?: Out;
  error?: string;
  fields?: Record<string, string>;
  aborted?: boolean;
}

interface QueryCacheEntry {
  data: unknown;
  fetchedAt: number;
}

interface RouteCacheEntry {
  url: string;
  chain: string[];
  dataByID: Record<string, unknown>;
  params: Record<string, string>;
  layoutKeys: Record<string, string>;
  headByID: Record<string, ArcHead>;
  fetchedAt: number;
}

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

export type SearchParamScalar = string | number | boolean;
export type SearchParamValue =
  | SearchParamScalar
  | null
  | undefined
  | readonly SearchParamScalar[];
export type SearchInput = Record<string, SearchParamValue> | URLSearchParams;

export interface NavigateOptions {
  replace?: boolean;
  scroll?: boolean;
  viewTransition?: boolean;
  shallow?: boolean;
  state?: unknown;
}

export interface Blocker {
  state: "unblocked" | "blocked";
  nextUrl: string | null;
  proceed: () => void;
  reset: () => void;
}

export interface NavLinkRenderState {
  isActive: boolean;
  isPending: boolean;
}

export interface PollOptions {
  /** Reload only the specified route IDs. */
  only?: string[];
  /** Disable polling when false. Default: true. */
  enabled?: boolean;
  /** Pause polling while the document is hidden. Default: true. */
  pauseInBackground?: boolean;
}

export interface WhenVisibleProps {
  /** Route ID (or list of route IDs) to reload when the element enters the viewport. */
  only: string | string[];
  fallback?: React.ReactNode;
  rootMargin?: string;
  once?: boolean;
  children: React.ReactNode;
}

type InternalNavigateOptions = NavigateOptions & {
  fromPopState?: boolean;
  revalidate?: boolean;
  only?: string[];
  background?: boolean;
  bypassBlocker?: "all" | Set<BlockerEntry>;
};

type ScrollAction =
  | { kind: "none" }
  | { kind: "top" }
  | { kind: "hash"; hash: string }
  | { kind: "restore"; key: string };

interface BlockerEntry {
  shouldBlock: (args: { currentUrl: string; nextUrl: string }) => boolean;
  onBlock: (nextUrl: string, opts?: InternalNavigateOptions) => void;
}

interface SnapshotHandler {
  get: () => unknown;
  restore: (value: unknown) => void;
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
  clearedCache?: boolean;
  callbacks?: PrefetchCallbacks;
}

const PREFETCH_MAX_ENTRIES = 16;
const PREFETCH_TTL_MS = 30_000;
const PREFETCH_INTENT_DELAY_MS = 60;
const ROUTE_CACHE_MAX_ENTRIES = 32;
const QUERY_CACHE_MAX_ENTRIES = 64;
const HISTORY_META_MAX_ENTRIES = 64;
const DEFAULT_GC_TIME_MS = 5 * 60_000;
const DEFAULT_PENDING_MS = 150;
const DEFAULT_PENDING_MIN_MS = 300;

function parseRelativeURL(raw: string): { pathname: string; search: string; hash: string } {
  const hashIdx = raw.indexOf("#");
  const hash = hashIdx === -1 ? "" : raw.slice(hashIdx);
  const beforeHash = hashIdx === -1 ? raw : raw.slice(0, hashIdx);
  const qIdx = beforeHash.indexOf("?");
  const search = qIdx === -1 ? "" : beforeHash.slice(qIdx);
  const pathname = (qIdx === -1 ? beforeHash : beforeHash.slice(0, qIdx)) || "/";
  return { pathname, search, hash };
}

function encodeSearchParams(input?: SearchInput): string {
  if (input == null) return "";
  if (input instanceof URLSearchParams) return input.toString();
  const params = new URLSearchParams();
  for (const [key, val] of Object.entries(input)) {
    if (val === undefined || val === null) continue;
    if (Array.isArray(val)) {
      for (const item of val) {
        if (item !== undefined && item !== null) {
          params.append(key, String(item));
        }
      }
    } else {
      params.append(key, String(val));
    }
  }
  return params.toString();
}

/**
 * Builds a relative URL from a Go `ServeMux` route pattern, path params,
 * optional search parameters, and optional fragment hash.
 */
export function buildHref(
  pattern: string,
  params?: Record<string, string | number>,
  search?: SearchInput,
  hash?: string
): string {
  const trimmed = pattern.endsWith("{$}") ? pattern.slice(0, -3) : pattern;
  const segments = trimmed.split("/");
  const built = segments.map((seg) => {
    if (seg.length >= 3 && seg.startsWith("{") && seg.endsWith("}")) {
      const rawName = seg.slice(1, -1);
      const isWildcard = rawName.endsWith("...");
      const name = isWildcard ? rawName.slice(0, -3) : rawName;
      if (!params || !Object.hasOwn(params, name) || params[name] == null) {
        throw new Error(`buildHref: missing route param "${name}" for pattern "${pattern}"`);
      }
      const value = String(params[name]);
      if (isWildcard) {
        const clean = value.replace(/^\/+/, "");
        return clean
          .split("/")
          .map((part) => encodeURIComponent(part))
          .join("/");
      }
      if (value === "") {
        throw new Error(`buildHref: empty route param "${name}" for pattern "${pattern}"`);
      }
      return encodeURIComponent(value);
    }
    return seg;
  });
  let out = built.join("/") || "/";
  const qs = encodeSearchParams(search);
  if (qs) out += `?${qs}`;
  if (hash) {
    out += hash.startsWith("#") ? hash : `#${hash}`;
  }
  return out;
}

function isPathActive(currentPath: string, targetPath: string, end: boolean): boolean {
  const norm = (p: string) => (p.length > 1 && p.endsWith("/") ? p.slice(0, -1) : p);
  const cur = norm(currentPath);
  const tgt = norm(targetPath);
  if (end || tgt === "/") return cur === tgt;
  return cur === tgt || cur.startsWith(`${tgt}/`);
}

function encodeQueryParams(input: unknown): string {
  if (input == null) return "";
  if (input instanceof URLSearchParams) {
    const entries = Array.from(input.entries()).sort((a, b) => a[0].localeCompare(b[0]));
    const sorted = new URLSearchParams();
    for (const [k, v] of entries) sorted.append(k, v);
    return sorted.toString();
  }
  if (typeof input !== "object") return "";
  const params = new URLSearchParams();
  const obj = input as Record<string, unknown>;
  for (const key of Object.keys(obj).sort()) {
    const val = obj[key];
    if (val === undefined || val === null) continue;
    if (Array.isArray(val)) {
      for (const item of val) {
        if (item !== undefined && item !== null) {
          params.append(key, String(item));
        }
      }
    } else {
      params.append(key, String(val));
    }
  }
  return params.toString();
}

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
  delayedPending: boolean;
  depth: number;
  navigate: (to: string, opts?: InternalNavigateOptions) => Promise<boolean>;
  prefetch: (to: string) => void;
  revalidate: (opts?: RevalidateOptions & { background?: boolean }) => Promise<boolean>;
  resolveHref: (
    route: string,
    opts?: { params?: Record<string, string | number>; search?: SearchInput; hash?: string }
  ) => string;
  getCurrentLocation: () => { url: string; hash: string };
  isNavigating: () => boolean;
  registerBlocker: (entry: BlockerEntry) => () => void;
  registerSnapshot: (key: string, handler: SnapshotHandler) => () => void;
  submitAction: <Out = unknown>(
    name: string,
    payload: unknown,
    opts?: ActionSubmitOptions
  ) => Promise<ActionResult<Out>>;
  runQuery: <Out = unknown>(
    name: string,
    input?: unknown,
    opts?: { signal?: AbortSignal; staleTime?: number; force?: boolean }
  ) => Promise<InternalQueryResult<Out>>;
  getCachedQuery: <Out = unknown>(name: string, input: unknown, staleTime: number) => { hit: true; data: Out } | { hit: false };
  peekCachedQuery: <Out = unknown>(name: string, input: unknown, staleTime: number) => { hit: true; data: Out } | { hit: false };
  subscribeClearCache: (listener: (source?: AbortSignal) => void) => () => void;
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

export type DevTraceKind = "document" | "navigation" | "revalidate" | "action" | "query" | "prefetch";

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
    hash: typeof window !== "undefined" ? window.location.hash : "",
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
  patterns,
  staleTime = 0,
  gcTime = DEFAULT_GC_TIME_MS,
  pendingMs = DEFAULT_PENDING_MS,
  pendingMinMs = DEFAULT_PENDING_MIN_MS,
}: {
  routes: RouteMap;
  errorFallback?: React.ComponentType<RouteErrorProps>;
  initialPayload?: InitPayload;
  fetchImpl?: typeof fetch;
  /** Optional map of page route ID to Go ServeMux pattern (merged over initialPayload.patterns). */
  patterns?: Record<string, string>;
  /** Milliseconds a cached route is treated as fresh before background revalidation. Default: 0 (disabled). */
  staleTime?: number;
  /** Milliseconds a route remains eligible for stale-while-revalidate hits. Default: 300000 (5 min). */
  gcTime?: number;
  /** Delay before `useNavigation().delayedPending` becomes true. Default: 150 ms. */
  pendingMs?: number;
  /** Minimum visible duration once `delayedPending` turns true. Default: 300 ms. */
  pendingMinMs?: number;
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

  const initialDeferFailedRef = useRef(false);

  const [state, setState] = useState<RouterState>(() => {
    const init = initialPayload ?? window.__ARC_INIT__ ?? { url: "/", chain: [], matches: [] };
    const store = initStoreRef.current!;
    const buffered = window.__ARC_DEFER__?.splice(0) ?? [];
    let deferErr: ArcError | null = null;
    for (const f of buffered) {
      store.push(f);
      if (!f.ok) initialDeferFailedRef.current = true;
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
  const scopedUpdateSeqRef = useRef<Map<string, number>>(new Map());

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
    (store: DeferStore, req: DevTrace | null, frame: DeferFrame, ownerUrl?: string) => {
      const targetUrl = ownerUrl ?? stateRef.current.url;
      if (!frame.ok) {
        routeCacheRef.current.delete(targetUrl);
      }
      const deliver = (f: DeferFrame) => {
        store.push(f);
        req?.defer(f);
        if (!f.ok) {
          routeCacheRef.current.delete(targetUrl);
        }
        const error = deferError(f);
        if (error) setError(error);
      };
      const tools = devToolsRef.current;
      if (tools) tools.deliverDefer(frame, deliver);
      else deliver(frame);
    },
    [setError]
  );

  const patternsRef = useRef<Record<string, string>>({});
  patternsRef.current = {
    ...(initialPayload?.patterns ?? (typeof window !== "undefined" ? window.__ARC_INIT__?.patterns : undefined) ?? {}),
    ...(patterns ?? {}),
  };

  const resolveHref = useCallback(
    (
      route: string,
      opts?: { params?: Record<string, string | number>; search?: SearchInput; hash?: string }
    ): string => {
      const pattern = patternsRef.current[route];
      if (!pattern) {
        throw new Error(`useHref: unknown route "${route}"`);
      }
      return buildHref(pattern, opts?.params, opts?.search, opts?.hash);
    },
    []
  );

  const blockersRef = useRef(new Set<BlockerEntry>());
  const registerBlocker = useCallback((entry: BlockerEntry) => {
    blockersRef.current.add(entry);
    return () => {
      blockersRef.current.delete(entry);
    };
  }, []);

  const snapshotHandlersRef = useRef(new Map<string, SnapshotHandler>());
  const registerSnapshot = useCallback((key: string, handler: SnapshotHandler) => {
    snapshotHandlersRef.current.set(key, handler);
    return () => {
      if (snapshotHandlersRef.current.get(key) === handler) {
        snapshotHandlersRef.current.delete(key);
      }
    };
  }, []);

  const getCurrentLocation = useCallback(
    () => ({ url: stateRef.current.url, hash: stateRef.current.hash }),
    []
  );
  const isNavigating = useCallback(() => stateRef.current.navigating, []);

  const sessionIDRef = useRef(Math.random().toString(36).slice(2, 8));
  const currentHistoryKeyRef = useRef<string>(
    (typeof window !== "undefined" &&
      (window.history?.state as { __arcKey?: string } | null)?.__arcKey) ||
      "initial"
  );
  const historyKeySeqRef = useRef(0);
  const shallowBaseRef = useRef<string>(state.url);
  const scrollPositionsRef = useRef(new Map<string, { x: number; y: number }>());
  const snapshotsRef = useRef(new Map<string, Record<string, unknown>>());
  const pendingScrollActionRef = useRef<ScrollAction>({ kind: "none" });
  const viewTransitionResolveRef = useRef<(() => void) | null>(null);

  const commitUpdate = useCallback((fn: () => void, useViewTransition?: boolean) => {
    const doc =
      typeof document !== "undefined"
        ? (document as Document & {
            startViewTransition?: (cb: () => void | Promise<void>) => unknown;
          })
        : null;
    if (useViewTransition && doc && typeof doc.startViewTransition === "function") {
      doc.startViewTransition(
        () =>
          new Promise<void>((resolve) => {
            viewTransitionResolveRef.current?.();
            viewTransitionResolveRef.current = resolve;
            startTransition(fn);
          })
      );
      return;
    }
    startTransition(fn);
  }, []);

  useLayoutEffect(() => {
    const resolve = viewTransitionResolveRef.current;
    if (resolve) {
      viewTransitionResolveRef.current = null;
      resolve();
    }
  }, [state.revision]);

  useEffect(() => {
    return () => {
      viewTransitionResolveRef.current?.();
      viewTransitionResolveRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (typeof window === "undefined" || !window.history || !("scrollRestoration" in window.history)) {
      return;
    }
    const prev = window.history.scrollRestoration;
    window.history.scrollRestoration = "manual";
    return () => {
      window.history.scrollRestoration = prev;
    };
  }, []);

  const saveCurrentEntryState = useCallback(() => {
    const key = currentHistoryKeyRef.current;
    if (typeof window !== "undefined") {
      const map = scrollPositionsRef.current;
      map.delete(key);
      if (map.size >= HISTORY_META_MAX_ENTRIES) {
        const oldest = map.keys().next().value;
        if (oldest !== undefined) map.delete(oldest);
      }
      map.set(key, { x: window.scrollX ?? 0, y: window.scrollY ?? 0 });
    }
    if (snapshotHandlersRef.current.size > 0) {
      const bag: Record<string, unknown> = {};
      for (const [snapKey, handler] of snapshotHandlersRef.current) {
        bag[snapKey] = handler.get();
      }
      const snaps = snapshotsRef.current;
      snaps.delete(key);
      if (snaps.size >= HISTORY_META_MAX_ENTRIES) {
        const oldest = snaps.keys().next().value;
        if (oldest !== undefined) snaps.delete(oldest);
      }
      snaps.set(key, bag);
    }
  }, []);

  const restoreSnapshotsForKey = useCallback((key: string) => {
    const bag = snapshotsRef.current.get(key);
    if (!bag) return;
    for (const [snapKey, handler] of snapshotHandlersRef.current) {
      if (Object.hasOwn(bag, snapKey)) {
        handler.restore(bag[snapKey]);
      }
    }
  }, []);

  const commitHistory = useCallback(
    (
      history: HistoryUpdate,
      url: string,
      hash: string,
      opts?: { scroll?: boolean; state?: unknown; shallow?: boolean }
    ) => {
      if (history === "none" || typeof window === "undefined" || !window.history) {
        return;
      }
      if (history === "push") {
        saveCurrentEntryState();
        const nextKey = `arc:${sessionIDRef.current}:${++historyKeySeqRef.current}`;
        currentHistoryKeyRef.current = nextKey;
        const userObj =
          opts?.state && typeof opts.state === "object" && !Array.isArray(opts.state)
            ? (opts.state as Record<string, unknown>)
            : null;
        const nextState: Record<string, unknown> = {
          ...(userObj ?? {}),
          __arcKey: nextKey,
        };
        if (opts?.shallow) {
          nextState.__arcShallowBase = shallowBaseRef.current;
        }
        window.history.pushState(nextState, "", url + hash);
        if (opts?.scroll === false) {
          pendingScrollActionRef.current = { kind: "none" };
        } else if (hash) {
          pendingScrollActionRef.current = { kind: "hash", hash };
        } else {
          pendingScrollActionRef.current = { kind: "top" };
        }
        return;
      }
      // replace
      const existing = window.history.state as Record<string, unknown> | null;
      const userObj =
        opts?.state && typeof opts.state === "object" && !Array.isArray(opts.state)
          ? (opts.state as Record<string, unknown>)
          : null;
      let nextState: unknown = null;
      if (userObj || opts?.shallow || (existing && typeof existing === "object" && "__arcKey" in existing)) {
        const merged: Record<string, unknown> = {
          ...(userObj ?? {}),
          __arcKey: currentHistoryKeyRef.current,
        };
        if (opts?.shallow) {
          merged.__arcShallowBase = shallowBaseRef.current;
        }
        nextState = merged;
      }
      window.history.replaceState(nextState, "", url + hash);
      if (opts?.scroll === false) {
        pendingScrollActionRef.current = { kind: "none" };
      } else if (hash) {
        pendingScrollActionRef.current = { kind: "hash", hash };
      } else {
        pendingScrollActionRef.current = { kind: "none" };
      }
    },
    [saveCurrentEntryState]
  );

  // Anti-flicker pending UI state (`pendingMs` show delay, `pendingMinMs` hold duration).
  const [delayedPending, setDelayedPending] = useState(false);
  const delayedPendingRef = useRef(false);
  const pendingShownAtRef = useRef<number | null>(null);
  const pendingShowTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pendingHideTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    const clearPendingTimers = () => {
      if (pendingShowTimerRef.current !== null) {
        clearTimeout(pendingShowTimerRef.current);
        pendingShowTimerRef.current = null;
      }
      if (pendingHideTimerRef.current !== null) {
        clearTimeout(pendingHideTimerRef.current);
        pendingHideTimerRef.current = null;
      }
    };
    clearPendingTimers();

    if (state.navigating) {
      if (delayedPendingRef.current) return;
      if (pendingMs <= 0) {
        delayedPendingRef.current = true;
        pendingShownAtRef.current = Date.now();
        setDelayedPending(true);
      } else {
        pendingShowTimerRef.current = setTimeout(() => {
          pendingShowTimerRef.current = null;
          delayedPendingRef.current = true;
          pendingShownAtRef.current = Date.now();
          setDelayedPending(true);
        }, pendingMs);
      }
    } else if (delayedPendingRef.current) {
      const elapsed = pendingShownAtRef.current ? Date.now() - pendingShownAtRef.current : pendingMinMs;
      const remain = Math.max(0, pendingMinMs - elapsed);
      if (remain === 0) {
        delayedPendingRef.current = false;
        pendingShownAtRef.current = null;
        setDelayedPending(false);
      } else {
        pendingHideTimerRef.current = setTimeout(() => {
          pendingHideTimerRef.current = null;
          delayedPendingRef.current = false;
          pendingShownAtRef.current = null;
          setDelayedPending(false);
        }, remain);
      }
    }
    return clearPendingTimers;
  }, [state.navigating, pendingMs, pendingMinMs]);

  useEffect(() => {
    const action = pendingScrollActionRef.current;
    if (action.kind === "none") return;
    pendingScrollActionRef.current = { kind: "none" };
    if (action.kind === "hash") {
      document.getElementById(fragmentID(action.hash))?.scrollIntoView();
      return;
    }
    if (action.kind === "top") {
      window.scrollTo?.(0, 0);
      return;
    }
    if (action.kind === "restore") {
      const pos = scrollPositionsRef.current.get(action.key);
      if (pos) {
        window.scrollTo?.(pos.x, pos.y);
      }
      restoreSnapshotsForKey(action.key);
    }
  }, [state.revision, restoreSnapshotsForKey]);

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
    const initialUrl = stateRef.current.url;
    const pushInitial = (frame: DeferFrame) => {
      if (stateRef.current.dev && !documentTraceRef.current) {
        earlyFramesRef.current.push({ frame, at: performance.now() });
      }
      pushDefer(store, documentTraceRef.current, frame, initialUrl);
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
  const routeCacheRef = useRef<Map<string, RouteCacheEntry>>(new Map());
  const queryCacheRef = useRef<Map<string, QueryCacheEntry>>(new Map());
  const cacheEpochRef = useRef(0);
  const clearCacheListenersRef = useRef(new Set<(source?: AbortSignal) => void>());
  const seededInitialCacheRef = useRef(false);

  const subscribeClearCache = useCallback((listener: (source?: AbortSignal) => void) => {
    clearCacheListenersRef.current.add(listener);
    return () => {
      clearCacheListenersRef.current.delete(listener);
    };
  }, []);

  if (!seededInitialCacheRef.current) {
    seededInitialCacheRef.current = true;
    if (staleTime > 0 && !state.routeError && !initialDeferFailedRef.current && state.chain.length > 0) {
      routeCacheRef.current.set(state.url, {
        url: state.url,
        chain: state.chain,
        dataByID: { ...state.dataByID },
        params: { ...state.params },
        layoutKeys: { ...state.layoutKeys },
        headByID: { ...state.headByID },
        fetchedAt: Date.now(),
      });
    }
  }

  const clearPrefetchCache = useCallback(() => {
    for (const entry of prefetchCacheRef.current.values()) {
      if (!entry.attached) entry.abort.abort();
    }
    prefetchCacheRef.current.clear();
  }, []);

  const clearAllClientState = useCallback((source?: AbortSignal) => {
    cacheEpochRef.current++;
    clearPrefetchCache();
    routeCacheRef.current.clear();
    queryCacheRef.current.clear();
    snapshotsRef.current.clear();
    for (const listener of clearCacheListenersRef.current) {
      listener(source);
    }
  }, [clearPrefetchCache]);

  const checkClearCache = useCallback(
    (res: Response, source?: AbortSignal): boolean => {
      if (res.headers.get("x-arc-clear-cache") === "1") {
        clearAllClientState(source);
        return true;
      }
      return false;
    },
    [clearAllClientState]
  );

  const saveRouteCacheEntry = useCallback(
    (entry: RouteCacheEntry) => {
      if (staleTime <= 0) return;
      const cache = routeCacheRef.current;
      cache.delete(entry.url);
      if (cache.size >= ROUTE_CACHE_MAX_ENTRIES) {
        const oldestKey = cache.keys().next().value;
        if (oldestKey !== undefined) cache.delete(oldestKey);
      }
      cache.set(entry.url, entry);
    },
    [staleTime]
  );

  useEffect(() => clearPrefetchCache, [clearPrefetchCache]);

  const applyCachedRoute = useCallback(
    (
      entry: RouteCacheEntry,
      history: HistoryUpdate,
      hash = "",
      opts?: { scroll?: boolean; state?: unknown; viewTransition?: boolean }
    ) => {
      const prevHead = appliedHeadRef.current ?? resolveHead(stateRef.current.chain, stateRef.current.headByID);
      const nextHead = resolveHead(entry.chain, entry.headByID);
      applyHead(nextHead, prevHead);
      appliedHeadRef.current = nextHead;
      shallowBaseRef.current = entry.url;
      commitHistory(history, entry.url, hash, opts);
      commitUpdate(() => {
        setState((prev) => ({
          url: entry.url,
          hash,
          chain: entry.chain,
          dataByID: { ...entry.dataByID },
          params: { ...entry.params },
          layoutKeys: { ...entry.layoutKeys },
          navigating: false,
          pendingUrl: null,
          error: null,
          routeError: null,
          buildError: prev.buildError,
          dev: prev.dev,
          headByID: { ...entry.headByID },
          revision: prev.revision + 1,
        }));
      }, opts?.viewTransition);
    },
    [commitHistory, commitUpdate]
  );

  const snapshotFromInit = useCallback((frame: InitPayload, store: DeferStore): RouteCacheEntry => {
    const prev = stateRef.current;
    const reloaded = new Set((frame.matches ?? []).map((m) => m.id));
    const active = new Set(frame.chain);
    const nextData: Record<string, unknown> = {};
    for (const id of frame.chain) {
      if (id in prev.dataByID) nextData[id] = prev.dataByID[id];
    }
    for (const m of frame.matches ?? []) {
      if (active.has(m.id)) nextData[m.id] = reviveData(m.data, store);
    }
    const nextHeadByID: Record<string, ArcHead> = {};
    for (const id of frame.chain) {
      if (frame.heads !== undefined && id in frame.heads) {
        nextHeadByID[id] = frame.heads[id];
      } else if ((frame.heads === undefined || !reloaded.has(id)) && id in prev.headByID) {
        nextHeadByID[id] = prev.headByID[id];
      }
    }
    return {
      url: frame.url,
      chain: frame.chain,
      dataByID: nextData,
      params: { ...(frame.params ?? {}) },
      layoutKeys: { ...(frame.layoutKeys ?? {}) },
      headByID: nextHeadByID,
      fetchedAt: Date.now(),
    };
  }, []);

  const applyInitFrame = useCallback(
    (
      frame: InitPayload,
      store: DeferStore,
      history: HistoryUpdate,
      hash = "",
      routeError: ArcError | null = null,
      opts?: { scroll?: boolean; state?: unknown; viewTransition?: boolean }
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
      shallowBaseRef.current = frame.url;
      commitHistory(history, frame.url, hash, opts);
      commitUpdate(() => {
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
          // Preserve an active routeError during partial reloads that did not reload the failed route.
          let preservedRouteError = activeRouteError;
          let preservedError = routeError;
          if (
            !activeRouteError &&
            !routeError &&
            frame.url === prev.url &&
            prev.routeError?.route &&
            frame.chain.includes(prev.routeError.route) &&
            !reloaded.has(prev.routeError.route)
          ) {
            preservedRouteError = prev.routeError;
            preservedError = prev.error;
          }
          const effErrIdx = preservedRouteError?.route ? frame.chain.indexOf(preservedRouteError.route) : -1;
          if (effErrIdx !== -1) {
            for (let i = effErrIdx; i < frame.chain.length; i++) {
              delete nextData[frame.chain[i]];
              delete nextLayoutKeys[frame.chain[i]];
            }
          }
          return {
            url: frame.url,
            hash: history === "none" && !hash ? prev.hash : hash,
            chain: frame.chain,
            dataByID: nextData,
            params: frame.params ?? {},
            layoutKeys: nextLayoutKeys,
            navigating: false,
            pendingUrl: null,
            error: preservedError,
            routeError: preservedRouteError,
            buildError: prev.buildError,
            dev: frame.dev ?? prev.dev,
            headByID: mergeHeads(prev.headByID),
            revision: prev.revision + 1,
          };
        });
      }, opts?.viewTransition);
    },
    [commitHistory, commitUpdate]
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
          if (checkClearCache(res)) {
            entry.clearedCache = true;
            deleteIfCurrent();
          }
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
    [checkClearCache, fetchFn, trace]
  );

  const navigate = useCallback(
    async (to: string, opts?: InternalNavigateOptions): Promise<boolean> => {
      const isReval = Boolean(opts?.revalidate);
      const isBgReval = isReval && Boolean(opts?.background);
      if (!isReval && !opts?.fromPopState && opts?.bypassBlocker !== "all") {
        const approved = opts?.bypassBlocker instanceof Set ? opts.bypassBlocker : null;
        for (const blocker of blockersRef.current) {
          if (approved?.has(blocker)) continue;
          if (blocker.shouldBlock({ currentUrl: stateRef.current.url, nextUrl: to })) {
            blocker.onBlock(to, opts);
            return false;
          }
        }
      }

      const hashIndex = to.indexOf("#");
      const path = hashIndex === -1 ? to : to.slice(0, hashIndex);
      const hash = hashIndex === -1 ? "" : to.slice(hashIndex);
      const history: HistoryUpdate =
        opts?.fromPopState || isReval ? "none" : opts?.replace ? "replace" : "push";
      const commitOpts = {
        scroll: opts?.scroll,
        state: opts?.state,
        viewTransition: opts?.viewTransition,
      };

      // Shallow navigation updates URL and history without executing Go loaders.
      if (opts?.shallow && !isReval) {
        navAbortRef.current?.abort();
        navSeqRef.current++;
        appliedUpdateSeqRef.current = 0;
        scopedUpdateSeqRef.current.clear();
        commitHistory(history, path, hash, { ...commitOpts, shallow: true });
        stateRef.current = { ...stateRef.current, url: path, hash };
        commitUpdate(() => {
          setState((prev) => ({
            ...prev,
            url: path,
            hash,
            navigating: false,
            pendingUrl: null,
            revision: prev.revision + 1,
          }));
        }, opts.viewTransition);
        return true;
      }

      if (!isBgReval) {
        navAbortRef.current?.abort();
      }
      let myNavSeq = navSeqRef.current;
      let myUpdateSeq = 0;
      const scopedOnly = isBgReval && opts?.only && opts.only.length > 0 ? opts.only : null;
      if (isReval) {
        myUpdateSeq = ++updateSeqRef.current;
      } else {
        myNavSeq = ++navSeqRef.current;
        appliedUpdateSeqRef.current = 0;
        scopedUpdateSeqRef.current.clear();
      }
      let appliedReval = false;
      const controller = new AbortController();
      if (!isBgReval) {
        navAbortRef.current = controller;
      }

      const canApply = () => {
        if (controller.signal.aborted) return false;
        if (!isReval) return true;
        if (myNavSeq !== navSeqRef.current || myUpdateSeq < appliedUpdateSeqRef.current) {
          return false;
        }
        if (scopedOnly) {
          for (const id of scopedOnly) {
            if (myUpdateSeq < (scopedUpdateSeqRef.current.get(id) ?? 0)) {
              return false;
            }
          }
        }
        return true;
      };
      const recordRevalSeq = () => {
        if (scopedOnly) {
          for (const id of scopedOnly) {
            scopedUpdateSeqRef.current.set(id, myUpdateSeq);
          }
        } else {
          appliedUpdateSeqRef.current = myUpdateSeq;
        }
      };
      const markCommitted = () => {
        if (isReval) {
          recordRevalSeq();
          appliedReval = true;
        } else {
          // Advance navSeq on commit as well so an action submitted on the old
          // page while this navigation was in flight cannot overwrite it.
          navSeqRef.current++;
          appliedUpdateSeqRef.current = 0;
          scopedUpdateSeqRef.current.clear();
        }
      };

      // Check client SWR route cache (opt-in via staleTime > 0).
      let backgroundSWR = false;
      let swrNavSeq = 0;
      let swrUpdateSeq = 0;
      if (!isReval && staleTime > 0) {
        const cachedRoute = routeCacheRef.current.get(path);
        if (cachedRoute) {
          const age = Date.now() - cachedRoute.fetchedAt;
          if (age >= gcTime) {
            routeCacheRef.current.delete(path);
          } else if (age < staleTime) {
            routeCacheRef.current.delete(path);
            routeCacheRef.current.set(path, cachedRoute);
            markCommitted();
            applyCachedRoute(cachedRoute, history, hash, commitOpts);
            return true;
          } else {
            // Stale-while-revalidate: render cached route immediately, then refresh in background.
            markCommitted();
            swrNavSeq = navSeqRef.current;
            swrUpdateSeq = ++updateSeqRef.current;
            applyCachedRoute(cachedRoute, history, hash, commitOpts);
            backgroundSWR = true;
          }
        }
      }

      if (!backgroundSWR && !isBgReval) {
        setState((prev) => ({
          ...prev,
          navigating: true,
          pendingUrl: isReval ? null : to,
        }));
      }

      const headers: Record<string, string> = {
        Accept: "application/x-ndjson",
      };
      const loadedHeader = isReval || backgroundSWR ? "" : buildLoadedHeader(stateRef.current);
      if (loadedHeader) {
        headers["X-Arc-Loaded"] = loadedHeader;
      }
      if (opts?.only && opts.only.length > 0) {
        headers["X-Arc-Only"] = opts.only.join(",");
      }

      const startEpoch = cacheEpochRef.current;

      // Check bounded prefetch cache (supports both completed and in-flight prefetches).
      if (!isReval && !backgroundSWR) {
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
              return await navigate(cached.redirect, { replace: true, bypassBlocker: "all" });
            }
            if (cached.error) {
              if (cached.errorPayload) {
                markCommitted();
                applyInitFrame(cached.errorPayload, cached.store, history, hash, cached.error, commitOpts);
              } else {
                setError(cached.error);
              }
              cached.callbacks = {
                onInit: () => {},
                onRedirect: () => {},
                onError: () => {},
                onDefer: (f, s) => {
                  if (!controller.signal.aborted) pushDefer(s, null, f, path);
                },
              };
              await cached.done;
              return false;
            }
            if (cached.init) {
              markCommitted();
              const snap = snapshotFromInit(cached.init, cached.store);
              applyInitFrame(cached.init, cached.store, history, hash, null, commitOpts);
              let hadDeferErr = false;
              cached.callbacks = {
                onInit: () => {},
                onRedirect: () => {},
                onError: () => {},
                onDefer: (f, s) => {
                  if (!f.ok) hadDeferErr = true;
                  if (!controller.signal.aborted) pushDefer(s, null, f, path);
                },
              };
              await cached.done;
              if (!controller.signal.aborted && !hadDeferErr && !cached.clearedCache && cacheEpochRef.current === startEpoch) {
                saveRouteCacheEntry({ ...snap, fetchedAt: Date.now() });
              }
              return true;
            }
            // Still in flight: attach callbacks to stream without a second HTTP request.
            let pendingSnap: RouteCacheEntry | null = null;
            let hadDeferErr = false;
            let attachedOK = false;
            cached.callbacks = {
              onInit: (init, s) => {
                if (!controller.signal.aborted) {
                  markCommitted();
                  attachedOK = true;
                  pendingSnap = snapshotFromInit(init, s);
                  applyInitFrame(init, s, history, hash, null, commitOpts);
                }
              },
              onRedirect: (loc) => {
                if (!controller.signal.aborted) void navigate(loc, { replace: true, bypassBlocker: "all" });
              },
              onError: (error, payload, s) => {
                if (controller.signal.aborted) return;
                if (payload) {
                  markCommitted();
                  applyInitFrame(payload, s, history, hash, error, commitOpts);
                } else {
                  setError(error);
                }
              },
              onDefer: (f, s) => {
                if (!f.ok) hadDeferErr = true;
                if (!controller.signal.aborted) pushDefer(s, null, f, path);
              },
            };
            await cached.done;
            if (pendingSnap && !controller.signal.aborted && !hadDeferErr && !cached.clearedCache && cacheEpochRef.current === startEpoch) {
              saveRouteCacheEntry({ ...(pendingSnap as RouteCacheEntry), fetchedAt: Date.now() });
            }
            return attachedOK;
          } finally {
            controller.signal.removeEventListener("abort", onAbort);
          }
        }
      }

      const canApplyCurrent = () =>
        backgroundSWR
          ? !controller.signal.aborted &&
            swrNavSeq === navSeqRef.current &&
            swrUpdateSeq >= appliedUpdateSeqRef.current
          : canApply();
      const effectiveHistory: HistoryUpdate = backgroundSWR ? "none" : history;

      const req = trace(isReval || backgroundSWR ? "revalidate" : "navigation", to);
      const markAborted = () => {
        if (req && !req.ended) req.update({ end: performance.now(), error: "aborted" });
      };

      try {
        const res = await fetchFn(path, { headers, signal: controller.signal });
        if (controller.signal.aborted) {
          markAborted();
          return false;
        }
        const clearedCache = checkClearCache(res);
        req?.update({ status: res.status });
        if (!isNDJSONResponse(res)) {
          if (backgroundSWR) routeCacheRef.current.delete(path);
          const error = await responseError(res);
          req?.update({ end: performance.now(), error: error.message });
          if (canApplyCurrent()) {
            if (isReval) recordRevalSeq();
            if (backgroundSWR) appliedUpdateSeqRef.current = swrUpdateSeq;
            setError(error);
          }
          return false;
        }
        const navStore = new DeferStore();
        let pendingSnap: RouteCacheEntry | null = null;
        let hadDeferErr = false;
        let hadRouteErr = false;
        let appliedOK = false;
        await readNDJSON(res, (frame) => {
          if (controller.signal.aborted) {
            markAborted();
            return;
          }
          if (frame.kind === "redirect" && typeof frame.location === "string") {
            if (backgroundSWR) routeCacheRef.current.delete(path);
            req?.update({ end: performance.now(), result: { redirect: frame.location } });
            if (canApplyCurrent()) {
              void navigate(frame.location, { replace: true, bypassBlocker: "all" });
            }
            return;
          }
          if (frame.kind === "error") {
            hadRouteErr = true;
            if (backgroundSWR) routeCacheRef.current.delete(path);
            const error = frameError(frame, res.status);
            req?.update({ end: performance.now(), error: error.message });
            if (!canApplyCurrent()) return;
            if (Array.isArray(frame.chain) && typeof frame.url === "string") {
              if (!backgroundSWR) markCommitted();
              else appliedUpdateSeqRef.current = swrUpdateSeq;
              applyInitFrame(frame as unknown as InitPayload, navStore, effectiveHistory, hash, error, backgroundSWR ? undefined : commitOpts);
            } else {
              if (isReval) recordRevalSeq();
              if (backgroundSWR) appliedUpdateSeqRef.current = swrUpdateSeq;
              setError(error);
            }
            return;
          }
          if (frame.kind === "init") {
            const init = frame as unknown as InitPayload;
            req?.update({ end: performance.now(), loaders: init.dev?.timingMs });
            if (!canApplyCurrent()) return;
            if (!backgroundSWR) markCommitted();
            else appliedUpdateSeqRef.current = swrUpdateSeq;
            appliedOK = true;
            pendingSnap = snapshotFromInit(init, navStore);
            applyInitFrame(init, navStore, effectiveHistory, hash, null, backgroundSWR ? undefined : commitOpts);
            return;
          }
          if (frame.kind === "defer") {
            const df = frame as unknown as DeferFrame;
            if (!df.ok) hadDeferErr = true;
            if ((!isReval && !backgroundSWR) || ((appliedReval || backgroundSWR) && canApplyCurrent())) {
              pushDefer(navStore, req, df, path);
            }
          }
        });
        if (
          pendingSnap &&
          !controller.signal.aborted &&
          !hadDeferErr &&
          !hadRouteErr &&
          !clearedCache &&
          cacheEpochRef.current === startEpoch
        ) {
          saveRouteCacheEntry({ ...(pendingSnap as RouteCacheEntry), fetchedAt: Date.now() });
        }
        return appliedOK && !hadRouteErr;
      } catch (err: unknown) {
        if ((err as { name?: string })?.name === "AbortError") {
          markAborted();
          return false;
        }
        if (backgroundSWR) routeCacheRef.current.delete(path);
        const message = err instanceof Error ? err.message : String(err);
        req?.update({ end: performance.now(), error: message });
        if (canApplyCurrent()) {
          if (isReval) recordRevalSeq();
          if (backgroundSWR) appliedUpdateSeqRef.current = swrUpdateSeq;
          setError({ message });
        }
        return false;
      }
    },
    [applyCachedRoute, applyInitFrame, checkClearCache, commitHistory, commitUpdate, fetchFn, gcTime, pushDefer, saveRouteCacheEntry, setError, snapshotFromInit, staleTime, trace]
  );

  const revalidate = useCallback(
    (opts?: RevalidateOptions & { background?: boolean }) => {
      clearPrefetchCache();
      if (opts?.only && opts.only.length > 0) {
        const onlySet = new Set(opts.only);
        for (const [key, entry] of routeCacheRef.current) {
          if (key === stateRef.current.url || entry.chain.some((id) => onlySet.has(id))) {
            routeCacheRef.current.delete(key);
          }
        }
      } else {
        cacheEpochRef.current++;
        routeCacheRef.current.clear();
      }
      return navigate(stateRef.current.url, {
        revalidate: true,
        only: opts?.only,
        background: opts?.background,
      });
    },
    [clearPrefetchCache, navigate]
  );

  const peekCachedQuery = useCallback(
    <Out = unknown,>(name: string, input: unknown, queryStaleTime: number): { hit: true; data: Out } | { hit: false } => {
      if (queryStaleTime <= 0) return { hit: false };
      const qs = encodeQueryParams(input);
      const cacheKey = qs ? `${name}?${qs}` : name;
      const cached = queryCacheRef.current.get(cacheKey);
      if (!cached || Date.now() - cached.fetchedAt >= queryStaleTime) return { hit: false };
      return { hit: true, data: cached.data as Out };
    },
    []
  );

  const getCachedQuery = useCallback(
    <Out = unknown,>(name: string, input: unknown, queryStaleTime: number): { hit: true; data: Out } | { hit: false } => {
      if (queryStaleTime <= 0) return { hit: false };
      const qs = encodeQueryParams(input);
      const cacheKey = qs ? `${name}?${qs}` : name;
      const cached = queryCacheRef.current.get(cacheKey);
      if (!cached) return { hit: false };
      if (Date.now() - cached.fetchedAt >= queryStaleTime) {
        queryCacheRef.current.delete(cacheKey);
        return { hit: false };
      }
      queryCacheRef.current.delete(cacheKey);
      queryCacheRef.current.set(cacheKey, cached);
      return { hit: true, data: cached.data as Out };
    },
    []
  );

  const runQuery = useCallback(
    async <Out = unknown,>(
      name: string,
      input?: unknown,
      opts?: { signal?: AbortSignal; staleTime?: number; force?: boolean }
    ): Promise<InternalQueryResult<Out>> => {
      const qs = encodeQueryParams(input);
      const cacheKey = qs ? `${name}?${qs}` : name;
      const queryStaleTime = opts?.staleTime ?? 0;
      if (!opts?.force && queryStaleTime > 0) {
        const hit = getCachedQuery<Out>(name, input, queryStaleTime);
        if (hit.hit) {
          return { ok: true, data: hit.data };
        }
      }

      const startEpoch = cacheEpochRef.current;
      const url = `/_arc/query/${encodeURIComponent(name)}${qs ? `?${qs}` : ""}`;
      const req = trace("query", qs ? `${name}?${qs}` : name);
      try {
        const res = await fetchFn(url, {
          method: "GET",
          headers: { Accept: "application/json" },
          signal: opts?.signal,
        });
        const cleared = checkClearCache(res, opts?.signal);
        req?.update({ status: res.status });
        const contentType = res.headers.get("content-type") ?? "";
        if (!contentType.includes("application/json")) {
          const text = (await res.text()).trim();
          const error = text || res.statusText || "query failed";
          req?.update({ end: performance.now(), error });
          return { ok: false, error };
        }
        const body = (await res.json()) as {
          ok?: boolean;
          data?: Out;
          error?: string;
          fields?: Record<string, string>;
          dev?: ArcError;
        };
        if (!res.ok || !body.ok) {
          const error = body.error || res.statusText || "query failed";
          req?.update({ end: performance.now(), error });
          if (body.dev) {
            setError({ ...body.dev, status: res.status });
          }
          return { ok: false, error, fields: body.fields };
        }
        req?.update({ end: performance.now(), result: body.data });
        if (!cleared && cacheEpochRef.current === startEpoch) {
          const cache = queryCacheRef.current;
          cache.delete(cacheKey);
          if (cache.size >= QUERY_CACHE_MAX_ENTRIES) {
            const oldestKey = cache.keys().next().value;
            if (oldestKey !== undefined) cache.delete(oldestKey);
          }
          cache.set(cacheKey, { data: body.data, fetchedAt: Date.now() });
        }
        return { ok: true, data: body.data };
      } catch (err: unknown) {
        if ((err as { name?: string })?.name === "AbortError") {
          if (req && !req.ended) req.update({ end: performance.now(), error: "aborted" });
          return { ok: false, aborted: true };
        }
        const message = err instanceof Error ? err.message : String(err);
        req?.update({ end: performance.now(), error: message });
        return { ok: false, error: message };
      }
    },
    [checkClearCache, fetchFn, getCachedQuery, setError, trace]
  );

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
        clearAllClientState();
        setState((prev) => ({ ...prev, buildError: null }));
        void revalidate();
      }
    };
    // A server without `arc dev` answers 404, which closes the stream for good.
    events.onerror = () => {
      if (events.readyState === EventSource.CLOSED) events.close();
    };
    return () => events.close();
  }, [clearAllClientState, devMode, revalidate]);

  useEffect(() => {
    const onPopState = () => {
      const histState = window.history.state as { __arcKey?: string; __arcShallowBase?: string } | null;
      const url = window.location.pathname + window.location.search;
      const hash = window.location.hash;

      // Native same-page #fragment navigation fires popstate with null state (no __arcKey).
      // Stamp a unique entry key and keep the browser's fragment scroll intact instead of
      // colliding with "initial" and yanking scroll back to the initial saved position.
      if (histState?.__arcKey == null && url === stateRef.current.url && hash !== "" && hash !== stateRef.current.hash) {
        const nextKey = `arc:${sessionIDRef.current}:${++historyKeySeqRef.current}`;
        currentHistoryKeyRef.current = nextKey;
        const baseState =
          histState && typeof histState === "object" && !Array.isArray(histState) ? histState : {};
        window.history.replaceState({ ...baseState, __arcKey: nextKey }, "", url + hash);
        pendingScrollActionRef.current = { kind: "none" };
        navAbortRef.current?.abort();
        setState((prev) => ({
          ...prev,
          hash,
          navigating: false,
          pendingUrl: null,
          revision: prev.revision + 1,
        }));
        return;
      }

      saveCurrentEntryState();
      const restoredKey = histState?.__arcKey ?? "initial";
      currentHistoryKeyRef.current = restoredKey;
      pendingScrollActionRef.current = { kind: "restore", key: restoredKey };

      // Back to the page on screen, or to another fragment of it: no request is
      // needed, but a navigation still pending must not replace the page later.
      if (url === stateRef.current.url) {
        navAbortRef.current?.abort();
        setState((prev) => ({
          ...prev,
          hash,
          navigating: false,
          pendingUrl: null,
          revision: prev.revision + 1,
        }));
        return;
      }
      // Shallow popstate within the same Go-loaded route updates URL locally without refetch.
      if (
        histState?.__arcShallowBase === shallowBaseRef.current ||
        (stateRef.current.url !== shallowBaseRef.current && url === shallowBaseRef.current)
      ) {
        navAbortRef.current?.abort();
        setState((prev) => ({
          ...prev,
          url,
          hash,
          navigating: false,
          pendingUrl: null,
          revision: prev.revision + 1,
        }));
        return;
      }
      void navigate(url + hash, { fromPopState: true });
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [navigate, saveCurrentEntryState]);

  const submitAction = useCallback(
    async <Out = unknown,>(
      name: string,
      payload: unknown,
      opts?: ActionSubmitOptions
    ): Promise<ActionResult<Out>> => {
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
      if (opts?.revalidate === false || (Array.isArray(opts?.revalidate) && opts.revalidate.length === 0)) {
        headers["X-Arc-Revalidate"] = "none";
      } else if (Array.isArray(opts?.revalidate) && opts.revalidate.length > 0) {
        headers["X-Arc-Only"] = opts.revalidate.join(",");
      }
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
        const clearedCache = checkClearCache(res);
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
        let pendingSnap: RouteCacheEntry | null = null;
        let revalUrl = stateRef.current.url;
        let revalEpoch = cacheEpochRef.current;
        let hadDeferErr = false;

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
            if (actionResult.ok) {
              cacheEpochRef.current++;
              revalEpoch = cacheEpochRef.current;
              routeCacheRef.current.clear();
            }
            return;
          }
          if (frame.kind === "redirect" && typeof frame.location === "string") {
            sawInitOrRedirect = true;
            if (canApplyRouteUpdate()) {
              appliedUpdateSeqRef.current = myUpdateSeq;
              appliedRouteUpdate = true;
              void navigate(frame.location, { replace: true, bypassBlocker: "all" });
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
              revalUrl = init.url;
              req?.update({ loaders: init.dev?.timingMs });
              pendingSnap = snapshotFromInit(init, revalStore);
              applyInitFrame(init, revalStore, init.url !== stateRef.current.url ? "push" : "none");
            }
            return;
          }
          if (frame.kind === "defer") {
            const df = frame as unknown as DeferFrame;
            if (!df.ok) hadDeferErr = true;
            if (appliedRouteUpdate && canApplyRouteUpdate()) {
              pushDefer(revalStore, req, df, revalUrl);
            }
          }
        });

        if (
          pendingSnap &&
          canApplyRouteUpdate() &&
          !hadDeferErr &&
          !clearedCache &&
          cacheEpochRef.current === revalEpoch
        ) {
          saveRouteCacheEntry({ ...(pendingSnap as RouteCacheEntry), fetchedAt: Date.now() });
        }

        if (pendingRedirect && !sawInitOrRedirect && canApplyRouteUpdate()) {
          appliedUpdateSeqRef.current = myUpdateSeq;
          void navigate(pendingRedirect, { replace: true, bypassBlocker: "all" });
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
    [applyInitFrame, checkClearCache, clearPrefetchCache, fetchFn, navigate, notifyPendingActions, pushDefer, saveRouteCacheEntry, setError, snapshotFromInit, trace]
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
    delayedPending,
    depth: 0,
    navigate,
    prefetch,
    revalidate,
    resolveHref,
    getCurrentLocation,
    isNavigating,
    registerBlocker,
    registerSnapshot,
    submitAction,
    runQuery,
    getCachedQuery,
    peekCachedQuery,
    subscribeClearCache,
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
  const parsed = parseRelativeURL(ctx.state.url);
  return {
    url: ctx.state.url,
    pathname: parsed.pathname,
    search: parsed.search,
    hash: ctx.state.hash || parsed.hash,
    chain: ctx.state.chain,
    navigating: ctx.state.navigating,
    delayedPending: ctx.delayedPending,
    pendingUrl: ctx.state.pendingUrl,
    error: ctx.state.error,
    navigate: ctx.navigate,
    revalidate: ctx.revalidate,
  };
}

/** Returns a typed builder that resolves a registered Go route ID + params + search into an href. */
export function useHref() {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useHref must be called inside ArcProvider");
  return ctx.resolveHref;
}

/**
 * Reads and updates the current URL's query parameters.
 * Pass `{ shallow: true }` to update the URL without re-running Go loaders.
 */
export function useSearchParams(): [
  URLSearchParams,
  (
    next: SearchInput | ((prev: URLSearchParams) => SearchInput),
    opts?: { replace?: boolean; shallow?: boolean; scroll?: boolean }
  ) => void,
] {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useSearchParams must be called inside ArcProvider");
  const { navigate, getCurrentLocation } = ctx;
  const parsed = parseRelativeURL(ctx.state.url);
  const searchParams = useMemo(() => new URLSearchParams(parsed.search), [parsed.search]);

  const setSearchParams = useCallback(
    (
      next: SearchInput | ((prev: URLSearchParams) => SearchInput),
      opts?: { replace?: boolean; shallow?: boolean; scroll?: boolean }
    ) => {
      const loc = getCurrentLocation();
      const current = parseRelativeURL(loc.url);
      const prevParams = new URLSearchParams(current.search);
      const nextInput = typeof next === "function" ? next(prevParams) : next;
      const qs = encodeSearchParams(nextInput);
      const hash = loc.hash || current.hash;
      const target = current.pathname + (qs ? `?${qs}` : "") + hash;
      void navigate(target, {
        replace: opts?.replace,
        shallow: opts?.shallow,
        scroll: opts?.scroll,
      });
    },
    [getCurrentLocation, navigate]
  );

  return [searchParams, setSearchParams];
}

/**
 * Captures ephemeral client state before leaving a history entry and restores it
 * when the user returns via browser Back/Forward (`popstate`).
 */
export function useSnapshot<T>(key: string, value: T, restore: (value: T) => void): void {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useSnapshot must be called inside ArcProvider");
  const { registerSnapshot } = ctx;
  const valueRef = useRef(value);
  valueRef.current = value;
  const restoreRef = useRef(restore);
  restoreRef.current = restore;

  useEffect(() => {
    return registerSnapshot(key, {
      get: () => valueRef.current,
      restore: (saved) => restoreRef.current(saved as T),
    });
  }, [registerSnapshot, key]);
}

/**
 * Blocks in-app navigations (and optionally `beforeunload`) while `shouldBlock`
 * is true, allowing the UI to prompt the user and either `proceed()` or `reset()`.
 */
export function useBlocker(
  shouldBlock: boolean | ((args: { currentUrl: string; nextUrl: string }) => boolean),
  opts?: { blockUnload?: boolean }
): Blocker {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useBlocker must be called inside ArcProvider");
  const { navigate, registerBlocker, getCurrentLocation } = ctx;
  const [blocked, setBlocked] = useState<{ nextUrl: string; navOpts?: InternalNavigateOptions } | null>(null);
  const blockedRef = useRef<{ nextUrl: string; navOpts?: InternalNavigateOptions } | null>(null);
  const shouldBlockRef = useRef(shouldBlock);
  shouldBlockRef.current = shouldBlock;
  const entryRef = useRef<BlockerEntry | null>(null);

  useEffect(() => {
    const entry: BlockerEntry = {
      shouldBlock: (args) => {
        const pred = shouldBlockRef.current;
        return typeof pred === "function" ? pred(args) : Boolean(pred);
      },
      onBlock: (nextUrl, navOpts) => {
        const next = { nextUrl, navOpts };
        blockedRef.current = next;
        setBlocked(next);
      },
    };
    entryRef.current = entry;
    const unregister = registerBlocker(entry);
    return () => {
      if (entryRef.current === entry) entryRef.current = null;
      unregister();
    };
  }, [registerBlocker]);

  useEffect(() => {
    if (shouldBlock === false && blockedRef.current !== null) {
      blockedRef.current = null;
      setBlocked(null);
    }
  }, [shouldBlock]);

  const blockUnload = opts?.blockUnload ?? true;
  const listenUnload = blockUnload && (shouldBlock === true || typeof shouldBlock === "function");
  useEffect(() => {
    if (!listenUnload || typeof window === "undefined") return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      const pred = shouldBlockRef.current;
      const active =
        typeof pred === "function"
          ? pred({ currentUrl: getCurrentLocation().url, nextUrl: "" })
          : Boolean(pred);
      if (active) {
        e.preventDefault();
      }
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [listenUnload, getCurrentLocation]);

  const proceed = useCallback(() => {
    const current = blockedRef.current;
    blockedRef.current = null;
    setBlocked(null);
    if (current) {
      const prevApproved =
        current.navOpts?.bypassBlocker instanceof Set ? current.navOpts.bypassBlocker : undefined;
      const nextApproved = new Set<BlockerEntry>(prevApproved);
      if (entryRef.current) nextApproved.add(entryRef.current);
      void navigate(current.nextUrl, { ...current.navOpts, bypassBlocker: nextApproved });
    }
  }, [navigate]);

  const reset = useCallback(() => {
    blockedRef.current = null;
    setBlocked(null);
  }, []);

  return {
    state: blocked ? "blocked" : "unblocked",
    nextUrl: blocked?.nextUrl ?? null,
    proceed,
    reset,
  };
}

/**
 * Periodically revalidates the current route (or a scoped subset via `only`)
 * without overlapping requests, pausing automatically when the tab is hidden.
 */
export function usePoll(intervalMs: number, opts?: PollOptions): void {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("usePoll must be called inside ArcProvider");
  const { revalidate, isNavigating } = ctx;
  const enabled = opts?.enabled ?? true;
  const pauseInBackground = opts?.pauseInBackground ?? true;
  const onlyKey = (opts?.only ?? []).join(",");

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout> | null = null;
    let inFlight = false;
    const only = onlyKey ? onlyKey.split(",") : undefined;

    const clear = () => {
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
    };

    const isHidden = () =>
      pauseInBackground && typeof document !== "undefined" && document.visibilityState === "hidden";

    const schedule = () => {
      clear();
      if (!active || isHidden()) return;
      timer = setTimeout(() => {
        void tick();
      }, intervalMs);
    };

    const tick = async () => {
      if (!active || inFlight || isHidden()) return;
      if (isNavigating()) {
        schedule();
        return;
      }
      inFlight = true;
      try {
        await revalidate(only ? { only, background: true } : { background: true });
      } finally {
        inFlight = false;
        if (active) schedule();
      }
    };

    const onVisibilityChange = () => {
      if (!active) return;
      if (isHidden()) {
        clear();
      } else {
        void tick();
      }
    };

    schedule();
    if (pauseInBackground && typeof document !== "undefined") {
      document.addEventListener("visibilitychange", onVisibilityChange);
    }
    return () => {
      active = false;
      clear();
      if (pauseInBackground && typeof document !== "undefined") {
        document.removeEventListener("visibilitychange", onVisibilityChange);
      }
    };
  }, [revalidate, isNavigating, enabled, intervalMs, onlyKey, pauseInBackground]);
}

/**
 * Defers loading one or more route IDs until the wrapper scrolls into view,
 * triggering a scoped `revalidate({ only })` and swapping `fallback` for `children`.
 */
export function WhenVisible({ only, fallback = null, rootMargin, once = true, children }: WhenVisibleProps) {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("WhenVisible must be rendered inside ArcProvider");
  const { revalidate } = ctx;
  const [loaded, setLoaded] = useState(false);
  const hostRef = useRef<HTMLDivElement | null>(null);
  const inFlightRef = useRef(false);
  const onlyKey = Array.isArray(only) ? only.join(",") : only;

  useEffect(() => {
    if (loaded && once) return;
    let active = true;
    const onlyList = onlyKey ? onlyKey.split(",") : [];
    let observer: IntersectionObserver | null = null;
    const load = () => {
      if (inFlightRef.current) return;
      inFlightRef.current = true;
      void revalidate({ only: onlyList, background: true })
        .then((ok) => {
          if (!active) return;
          if (ok) {
            if (once) observer?.disconnect();
            setLoaded(true);
          }
        })
        .finally(() => {
          inFlightRef.current = false;
        });
    };
    const el = hostRef.current;
    if (!el || typeof IntersectionObserver === "undefined") {
      load();
      return () => {
        active = false;
      };
    }
    observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          load();
        }
      },
      rootMargin ? { rootMargin } : undefined
    );
    observer.observe(el);
    return () => {
      active = false;
      observer?.disconnect();
    };
  }, [revalidate, loaded, once, onlyKey, rootMargin]);

  return <div ref={hostRef}>{loaded ? children : fallback}</div>;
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
  const { submitAction } = ctx;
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
    async (input: In | FormData, opts?: ActionSubmitOptions) => {
      const seq = ++seqRef.current;
      inFlightRef.current++;
      setPending(true);
      setError(null);
      setFieldErrors({});
      try {
        const res = await submitAction<Out>(name, input, opts);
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
    [submitAction, name]
  );

  return { submit, pending, error, fieldErrors, data, reset };
}

/**
 * Fetches a typed read-only server query (`GET /_arc/query/{name}`).
 * Re-fetches when the serialized query parameters change and aborts stale requests.
 */
export function useQuery<In = Record<string, unknown>, Out = unknown>(
  name: string,
  input?: In,
  opts?: QueryOptions
): QueryResult<Out> {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useQuery must be called inside ArcProvider");
  const { runQuery, getCachedQuery, peekCachedQuery, subscribeClearCache } = ctx;

  const enabled = opts?.enabled ?? true;
  const staleTime = opts?.staleTime ?? 0;
  const qs = encodeQueryParams(input);
  const inputRef = useRef(input);
  inputRef.current = input;
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;

  const [data, setData] = useState<Out | undefined>(() => {
    if (!enabled) return undefined;
    const hit = peekCachedQuery<Out>(name, input, staleTime);
    return hit.hit ? hit.data : undefined;
  });
  const [error, setError] = useState<string | null>(null);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [fetching, setFetching] = useState<boolean>(() => {
    if (!enabled) return false;
    return !peekCachedQuery<Out>(name, input, staleTime).hit;
  });
  const abortRef = useRef<AbortController | null>(null);
  const seqRef = useRef(0);
  const prevNameRef = useRef(name);

  const execute = useCallback(
    async (force: boolean): Promise<Out | undefined> => {
      abortRef.current?.abort();
      if (!force && staleTime > 0) {
        const hit = getCachedQuery<Out>(name, inputRef.current, staleTime);
        if (hit.hit) {
          seqRef.current++;
          setData(hit.data);
          setError(null);
          setFields({});
          setFetching(false);
          return hit.data;
        }
      }
      const seq = ++seqRef.current;
      const controller = new AbortController();
      abortRef.current = controller;
      setFetching(true);
      setError(null);
      setFields({});
      const res = await runQuery<Out>(name, inputRef.current, {
        signal: controller.signal,
        staleTime,
        force,
      });
      if (seq !== seqRef.current || res.aborted) {
        return undefined;
      }
      setFetching(false);
      if (!res.ok) {
        setError(res.error ?? "query failed");
        setFields(res.fields ?? {});
        return undefined;
      }
      setData(res.data);
      setError(null);
      setFields({});
      return res.data;
    },
    [getCachedQuery, name, runQuery, staleTime]
  );

  const executeRef = useRef(execute);
  executeRef.current = execute;

  useEffect(() => {
    if (prevNameRef.current !== name) {
      prevNameRef.current = name;
      const hit = enabled ? peekCachedQuery<Out>(name, inputRef.current, staleTime) : { hit: false as const };
      setData(hit.hit ? hit.data : undefined);
      setError(null);
      setFields({});
    }
    if (!enabled) {
      abortRef.current?.abort();
      setFetching(false);
      return;
    }
    void execute(false);
    return () => {
      abortRef.current?.abort();
    };
  }, [enabled, execute, name, peekCachedQuery, qs, staleTime]);

  useEffect(() => {
    return subscribeClearCache((source) => {
      if (source && source === abortRef.current?.signal) return;
      abortRef.current?.abort();
      seqRef.current++;
      setData(undefined);
      setError(null);
      setFields({});
      if (enabledRef.current) {
        void executeRef.current(true);
      } else {
        setFetching(false);
      }
    });
  }, [subscribeClearCache]);

  const refetch = useCallback(() => execute(true), [execute]);

  return {
    data,
    error,
    fields,
    loading: fetching && data === undefined,
    fetching,
    refetch,
  };
}

/**
 * Independent, non-navigating mutation and query runner (for inline toggles,
 * deletes, combobox loads, and concurrent row operations).
 */
export function useFetcher<Out = unknown>(): FetcherResult<Out> {
  const ctx = useContext(RouterContext);
  if (!ctx) throw new Error("useFetcher must be called inside ArcProvider");
  const { submitAction, runQuery } = ctx;

  const [state, setState] = useState<"idle" | "submitting" | "loading">("idle");
  const [data, setData] = useState<Out | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => () => abortRef.current?.abort(), []);

  const reset = useCallback(() => {
    abortRef.current?.abort();
    seqRef.current++;
    setState("idle");
    setData(undefined);
    setError(null);
    setFieldErrors({});
  }, []);

  const submit = useCallback(
    async (name: string, input?: unknown, opts?: ActionSubmitOptions): Promise<ActionResult<Out>> => {
      const seq = ++seqRef.current;
      setState("submitting");
      setError(null);
      setFieldErrors({});
      const res = await submitAction<Out>(name, input ?? {}, opts);
      if (seq === seqRef.current) {
        setState("idle");
        if (!res.ok) {
          setError(res.error ?? "action failed");
          setFieldErrors(res.fields ?? {});
        } else {
          setData(res.data);
          setError(null);
          setFieldErrors({});
        }
      }
      return res;
    },
    [submitAction]
  );

  const load = useCallback(
    async <QOut = Out,>(name: string, input?: unknown, opts?: { staleTime?: number }): Promise<QOut | undefined> => {
      abortRef.current?.abort();
      const seq = ++seqRef.current;
      const controller = new AbortController();
      abortRef.current = controller;
      setState("loading");
      setError(null);
      setFieldErrors({});
      const res = await runQuery<QOut>(name, input, {
        signal: controller.signal,
        staleTime: opts?.staleTime,
      });
      if (seq !== seqRef.current || res.aborted) {
        return undefined;
      }
      setState("idle");
      if (!res.ok) {
        setError(res.error ?? "query failed");
        setFieldErrors(res.fields ?? {});
        return undefined;
      }
      setData(res.data as unknown as Out);
      setError(null);
      setFieldErrors({});
      return res.data;
    },
    [runQuery]
  );

  return { state, data, error, fieldErrors, submit, load, reset };
}

export type QueryMap = Record<string, { input: unknown; output: unknown }>;

export type ActionMap = Record<string, { input: unknown; output: unknown }>;

/** A path that matches `P`, optionally followed by a query string or fragment. */
export type ArcHref<P extends string> = P | `${P}?${string}` | `${P}#${string}`;

type LinkBaseProps = Omit<React.AnchorHTMLAttributes<HTMLAnchorElement>, "href"> & {
  replace?: boolean;
  prefetch?: PrefetchMode;
  scroll?: boolean;
  viewTransition?: boolean;
  shallow?: boolean;
  state?: unknown;
};

export type LinkProps =
  | (LinkBaseProps & {
      to: string;
      route?: undefined;
      params?: undefined;
      search?: undefined;
      hash?: undefined;
    })
  | (LinkBaseProps & {
      to?: undefined;
      route: string;
      params?: Record<string, string | number>;
      search?: SearchInput;
      hash?: string;
    });

type NavLinkExtraProps = {
  end?: boolean;
  className?: string | ((state: NavLinkRenderState) => string);
  style?: React.CSSProperties | ((state: NavLinkRenderState) => React.CSSProperties);
  children?: React.ReactNode | ((state: NavLinkRenderState) => React.ReactNode);
};

export type NavLinkProps =
  | (Omit<LinkBaseProps, "className" | "style" | "children"> &
      NavLinkExtraProps & {
        to: string;
        route?: undefined;
        params?: undefined;
        search?: undefined;
        hash?: undefined;
      })
  | (Omit<LinkBaseProps, "className" | "style" | "children"> &
      NavLinkExtraProps & {
        to?: undefined;
        route: string;
        params?: Record<string, string | number>;
        search?: SearchInput;
        hash?: string;
      });

export type FormProps<Out = unknown> = Omit<
  React.FormHTMLAttributes<HTMLFormElement>,
  "action"
> & {
  action: string;
  onResult?: (res: ActionResult<Out>) => void;
  resetOnSuccess?: boolean;
  /** Pass `false` to skip revalidation, or a list of route IDs to revalidate selectively. */
  revalidate?: boolean | string[];
};

type ParamKeys<T> = {
  [P in keyof T]: string extends P ? never : number extends P ? never : symbol extends P ? never : P;
}[keyof T];

type RouteParamsSpec<T> = [ParamKeys<T>] extends [never]
  ? string extends keyof T
    ? [T[string & keyof T]] extends [never]
      ? { required: false; params: Record<string, never> }
      : { required: false; params: Record<string, string | number> }
    : { required: false; params: Record<string, never> }
  : { required: true; params: { [P in ParamKeys<T>]: string | number } };

type TypedRouteTarget<
  TParams extends { [K in keyof TParams]: Record<string, string> },
  K extends keyof TParams & string,
> = RouteParamsSpec<TParams[K]>["required"] extends true
  ? { route: K; params: RouteParamsSpec<TParams[K]>["params"]; search?: SearchInput; hash?: string }
  : { route: K; params?: RouteParamsSpec<TParams[K]>["params"]; search?: SearchInput; hash?: string };

/**
 * Creates strongly typed route, action, and query hooks bound to your generated
 * `ArcRoutes`, `ArcActions`, `ArcParams`, `ArcPath`, and `ArcQueries` types from `arc.gen.ts`.
 */
export function createTypedHooks<
  TRoutes extends object,
  TActions extends { [K in keyof TActions]: { input: unknown; output: unknown } },
  TParams extends { [K in keyof TParams]: Record<string, string> } = Record<
    keyof TRoutes,
    Record<string, string>
  >,
  TPath extends string = string,
  TQueries extends { [K in keyof TQueries]: { input: unknown; output: unknown } } = Record<
    string,
    { input: unknown; output: unknown }
  >,
>() {
  return {
    useLoaderData<K extends keyof TRoutes & string>(routeID?: K): TRoutes[K] {
      return useLoaderData<TRoutes[K]>(routeID);
    },
    useAction<K extends keyof TActions & string>(name: K) {
      return useAction<TActions[K]["input"], TActions[K]["output"]>(name);
    },
    useQuery<K extends keyof TQueries & string>(
      name: K,
      input?: TQueries[K]["input"],
      opts?: QueryOptions
    ): QueryResult<TQueries[K]["output"]> {
      return useQuery<TQueries[K]["input"], TQueries[K]["output"]>(name, input, opts);
    },
    useParams<K extends keyof TParams & string>(routeID: K): TParams[K] {
      return useParams(routeID) as TParams[K];
    },
    useHref(): <K extends keyof TParams & string>(
      route: K,
      ...args: RouteParamsSpec<TParams[K]>["required"] extends true
        ? [opts: { params: RouteParamsSpec<TParams[K]>["params"]; search?: SearchInput; hash?: string }]
        : [opts?: { params?: RouteParamsSpec<TParams[K]>["params"]; search?: SearchInput; hash?: string }]
    ) => string {
      return useHref() as <K extends keyof TParams & string>(
        route: K,
        ...args: RouteParamsSpec<TParams[K]>["required"] extends true
          ? [opts: { params: RouteParamsSpec<TParams[K]>["params"]; search?: SearchInput; hash?: string }]
          : [opts?: { params?: RouteParamsSpec<TParams[K]>["params"]; search?: SearchInput; hash?: string }]
      ) => string;
    },
    usePrefetch(): (to: ArcHref<TPath>) => void {
      return usePrefetch() as (to: ArcHref<TPath>) => void;
    },
    Link: Link as <K extends keyof TParams & string = never>(
      props:
        | (LinkBaseProps & { to: ArcHref<TPath>; route?: undefined; params?: undefined; search?: undefined; hash?: undefined })
        | (LinkBaseProps & { to?: undefined } & TypedRouteTarget<TParams, K>)
    ) => React.ReactElement,
    NavLink: NavLink as <K extends keyof TParams & string = never>(
      props:
        | (Omit<LinkBaseProps, "className" | "style" | "children"> &
            NavLinkExtraProps & { to: ArcHref<TPath>; route?: undefined; params?: undefined; search?: undefined; hash?: undefined })
        | (Omit<LinkBaseProps, "className" | "style" | "children"> &
            NavLinkExtraProps & { to?: undefined } & TypedRouteTarget<TParams, K>)
    ) => React.ReactElement,
    Form: Form as <K extends keyof TActions & string>(
      props: Omit<FormProps<TActions[K]["output"]>, "action"> & { action: K }
    ) => React.ReactElement,
  };
}

function resolveLinkTarget(
  ctx: RouterContextValue | null,
  to?: string,
  route?: string,
  params?: Record<string, string | number>,
  search?: SearchInput,
  hash?: string
): string {
  if (to !== undefined) return to;
  if (route !== undefined) {
    if (!ctx) throw new Error("<Link route=...> must be rendered inside ArcProvider");
    return ctx.resolveHref(route, { params, search, hash });
  }
  return "/";
}

export function Link({
  to,
  route,
  params,
  search,
  hash,
  replace,
  prefetch = "none",
  scroll,
  viewTransition,
  shallow,
  state,
  onClick,
  onMouseEnter,
  onMouseLeave,
  onFocus,
  onBlur,
  children,
  ...rest
}: LinkProps) {
  const ctx = useContext(RouterContext);
  const href = resolveLinkTarget(ctx, to, route, params, search, hash);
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
      prefetchFn(href);
    }, PREFETCH_INTENT_DELAY_MS);
  }, [cancelIntent, prefetchFn, prefetch, href]);

  useEffect(() => cancelIntent, [cancelIntent]);

  useEffect(() => {
    if (!prefetchFn || prefetch !== "render" || isSaveDataEnabled()) return;
    const el = anchorRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        prefetchFn(href);
        observer.disconnect();
      }
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [prefetchFn, prefetch, href]);

  return (
    <a
      ref={anchorRef}
      href={href}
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
        const hashIndex = href.indexOf("#");
        const path = hashIndex === -1 ? href : href.slice(0, hashIndex);
        // A fragment on the current page: let the browser scroll to it.
        if (hashIndex !== -1 && (path === "" || path === ctx.state.url)) return;
        e.preventDefault();
        void ctx.navigate(href, { replace, scroll, viewTransition, shallow, state });
      }}
    >
      {children}
    </a>
  );
}

/**
 * Navigation link that computes active and pending state on path segment
 * boundaries and sets `aria-current="page"` when active.
 */
export function NavLink({
  end = false,
  className,
  style,
  children,
  "aria-current": ariaCurrent,
  to,
  route,
  params,
  search,
  hash,
  ...rest
}: NavLinkProps) {
  const ctx = useContext(RouterContext);
  const href = resolveLinkTarget(ctx, to, route, params, search, hash);
  const targetPathname = parseRelativeURL(href).pathname;
  const currentPathname = ctx ? parseRelativeURL(ctx.state.url).pathname : "";
  const pendingPathname = ctx?.state.pendingUrl ? parseRelativeURL(ctx.state.pendingUrl).pathname : "";

  const renderState: NavLinkRenderState = {
    isActive: ctx ? isPathActive(currentPathname, targetPathname, end) : false,
    isPending: Boolean(pendingPathname && isPathActive(pendingPathname, targetPathname, end)),
  };

  const resolvedClass = typeof className === "function" ? className(renderState) : className;
  const resolvedStyle = typeof style === "function" ? style(renderState) : style;
  const resolvedChildren = typeof children === "function" ? children(renderState) : children;

  return (
    <Link
      {...rest}
      to={href}
      className={resolvedClass}
      style={resolvedStyle}
      aria-current={ariaCurrent ?? (renderState.isActive ? "page" : undefined)}
    >
      {resolvedChildren}
    </Link>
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
  revalidate,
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
          .submitAction<Out>(action, payload, revalidate !== undefined ? { revalidate } : undefined)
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
