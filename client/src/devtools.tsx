import React, { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import type { DeferError, DeferFrame, TrackedPromise } from "./defer.js";
import { devTrace, type DevRequest } from "./devtrace.js";
import {
  registerDevTools,
  resolveHead,
  useRouterInternals,
  type ArcError,
  type ArcHead,
  type DevTrace,
  type DevTraceKind,
  type SourceSnippet,
} from "./router.js";

interface ManifestRoute {
  id: string;
  pattern: string;
  layout: boolean;
  parent?: string;
  goType: string;
  source?: string;
}

interface ManifestAction {
  name: string;
  input: string;
  output: string;
  source?: string;
  inputExample?: unknown;
}

interface Manifest {
  routes: ManifestRoute[];
  actions: ManifestAction[];
  queries?: ManifestAction[];
}

type Tab = "routes" | "network" | "actions" | "head";

const CSS = `
:host { all: initial; }
* { box-sizing: border-box; }
.root { font: 12px/1.45 ui-monospace, SFMono-Regular, Menlo, monospace; color: #e4e4e7; }
button { font: inherit; color: inherit; background: #27272a; border: 1px solid #3f3f46; border-radius: 4px; padding: 2px 8px; cursor: pointer; }
button:hover { background: #3f3f46; }
.toggle { position: fixed; left: 12px; bottom: 12px; z-index: 2147483646; padding: 4px 10px; background: #18181b; box-shadow: 0 2px 8px rgba(0,0,0,.4); }
.toggle .dot { display: inline-block; width: 8px; height: 8px; margin-left: 6px; border-radius: 50%; background: #f87171; }
.panel { position: fixed; left: 0; right: 0; bottom: 0; height: 40vh; z-index: 2147483646; display: flex; flex-direction: column; background: #18181b; border-top: 1px solid #3f3f46; }
.tabs { display: flex; gap: 4px; align-items: center; padding: 6px 8px; border-bottom: 1px solid #3f3f46; }
.tabs .active { background: #3f3f46; border-color: #71717a; }
.tabs .spacer { flex: 1; }
.body { flex: 1; overflow: auto; padding: 8px; }
.split { display: grid; grid-template-columns: minmax(180px, 30%) 1fr; gap: 12px; height: 100%; }
.list { overflow: auto; }
.row { display: flex; gap: 8px; align-items: baseline; padding: 2px 4px; border-radius: 3px; cursor: pointer; }
.row:hover { background: #27272a; }
.row.selected { background: #3f3f46; }
.muted { color: #a1a1aa; }
.active-route { color: #4ade80; }
.err { color: #f87171; }
.warn { color: #fbbf24; }
pre { margin: 0; padding: 8px; background: #09090b; border-radius: 4px; white-space: pre-wrap; word-break: break-word; }
.kv { display: grid; grid-template-columns: max-content 1fr; gap: 2px 12px; margin-bottom: 8px; }
.bar-track { position: relative; height: 14px; background: #27272a; border-radius: 2px; }
.bar { position: absolute; top: 2px; height: 10px; border-radius: 2px; background: #60a5fa; }
.bar.defer { background: #a78bfa; }
.bar.failed { background: #f87171; }
textarea { width: 100%; min-height: 80px; font: inherit; color: inherit; background: #09090b; border: 1px solid #3f3f46; border-radius: 4px; padding: 6px; }
select { font: inherit; color: inherit; background: #27272a; border: 1px solid #3f3f46; border-radius: 4px; padding: 2px 4px; }
.card { max-width: 420px; border: 1px solid #3f3f46; border-radius: 6px; overflow: hidden; }
.card img { display: block; width: 100%; max-height: 200px; object-fit: cover; }
.card div { padding: 8px; }
.overlay { position: fixed; inset: 0; z-index: 2147483647; display: flex; align-items: flex-start; justify-content: center; padding: 6vh 16px; background: rgba(0,0,0,.6); }
.overlay .box { width: min(960px, 100%); max-height: 88vh; overflow: auto; padding: 20px; background: #18181b; border: 1px solid #f87171; border-radius: 8px; }
.overlay h1 { margin: 0 0 8px; font-size: 15px; color: #f87171; }
.snippet { margin-bottom: 8px; }
.snippet .ln { display: inline-block; width: 4ch; margin-right: 1ch; text-align: right; color: #71717a; }
.snippet .hl { display: block; background: rgba(248,113,113,.18); }
label { display: inline-flex; gap: 4px; align-items: center; }
`;

function ShadowRoot({ children }: { children: React.ReactNode }) {
  const [root, setRoot] = useState<ShadowRoot | null>(null);
  useEffect(() => {
    const host = document.createElement("arc-devtools");
    document.body.appendChild(host);
    setRoot(host.attachShadow({ mode: "open" }));
    return () => host.remove();
  }, []);
  if (!root) return null;
  return createPortal(
    <div className="root">
      <style>{CSS}</style>
      {children}
    </div>,
    root
  );
}

function openInEditor(viteOrigin: string, source: string | undefined): void {
  if (!source) return;
  void fetch(`${viteOrigin}/__open-in-editor?file=${encodeURIComponent(source)}`, { mode: "no-cors" });
}

function SourceLink({ source }: { source?: string }) {
  const { state } = useRouterInternals();
  if (!source) return null;
  const short = source.split("/").slice(-2).join("/");
  return (
    <button title={`Open ${source} in your editor`} onClick={() => openInEditor(state.dev?.viteOrigin ?? "", source)}>
      {short}
    </button>
  );
}

function stringifyData(value: unknown): string {
  const text = JSON.stringify(
    value,
    (_key, v) => {
      if (v instanceof Promise) {
        const p = v as TrackedPromise;
        if (p.status === "fulfilled") return { "Promise<fulfilled>": p.value };
        if (p.status === "rejected") return { "Promise<rejected>": p.reason?.message };
        return "Promise<pending>";
      }
      return v;
    },
    2
  );
  return text && text.length > 20000 ? `${text.slice(0, 20000)}\n…` : (text ?? "undefined");
}

/** Fetches the route manifest, again for each `arc dev` build. */
function useManifest(generation: string | undefined): Manifest | null {
  const { fetch: fetchFn } = useRouterInternals();
  const [manifest, setManifest] = useState<Manifest | null>(null);
  useEffect(() => {
    let cancelled = false;
    fetchFn("/_arc/dev/manifest")
      .then((res) => (res.ok ? (res.json() as Promise<Manifest>) : null))
      .then((m) => {
        if (!cancelled && m) setManifest(m);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [fetchFn, generation]);
  return manifest;
}

function routeDepth(route: ManifestRoute, byID: Map<string, ManifestRoute>): number {
  let depth = 0;
  for (let p = route.parent; p; p = byID.get(p)?.parent) depth++;
  return depth;
}

function RoutesTab({ manifest }: { manifest: Manifest | null }) {
  const { state, revalidate } = useRouterInternals();
  const leaf = state.chain[state.chain.length - 1];
  const [selected, setSelected] = useState<string | undefined>(leaf);
  const routes: ManifestRoute[] =
    manifest?.routes ?? state.chain.map((id) => ({ id, pattern: "", layout: false, goType: "" }));
  const byID = useMemo(() => new Map(routes.map((r) => [r.id, r] as const)), [routes]);
  const current = byID.get(selected ?? leaf);
  const timing = current ? state.dev?.timingMs[current.id] : undefined;
  const active = current ? state.chain.includes(current.id) : false;

  return (
    <div className="split">
      <div className="list">
        {routes.map((r) => (
          <div
            key={r.id}
            className={`row ${r.id === current?.id ? "selected" : ""}`}
            style={{ paddingLeft: 4 + routeDepth(r, byID) * 12 }}
            onClick={() => setSelected(r.id)}
          >
            <span className={state.chain.includes(r.id) ? "active-route" : ""}>{r.id}</span>
            <span className="muted">{r.pattern}</span>
          </div>
        ))}
      </div>
      <div>
        {current && (
          <>
            <div className="kv">
              <span className="muted">route</span>
              <span>{current.id}{current.layout ? " (layout)" : ""}</span>
              <span className="muted">pattern</span>
              <span>{current.pattern}</span>
              <span className="muted">Go type</span>
              <span>{current.goType}</span>
              <span className="muted">source</span>
              <span><SourceLink source={current.source} /></span>
              <span className="muted">loader</span>
              <span>{!active ? "not active" : timing === undefined ? "reused (not reloaded)" : `${timing.toFixed(2)} ms`}</span>
              <span className="muted">params</span>
              <span>{JSON.stringify(state.params)}</span>
            </div>
            <div style={{ marginBottom: 8 }}>
              <button onClick={() => void revalidate()}>Revalidate all loaders</button>
            </div>
            {active && <pre>{stringifyData(state.dataByID[current.id])}</pre>}
          </>
        )}
      </div>
    </div>
  );
}

function useRequests(): DevRequest[] {
  return useSyncExternalStore(devTrace.subscribe, devTrace.list, devTrace.list);
}

function RequestRow({ req }: { req: DevRequest }) {
  const lastDefer = req.defers.reduce((max, d) => Math.max(max, d.at), 0);
  const total = Math.max((req.end ?? performance.now()) - req.start, lastDefer - req.start, 1);
  const pct = (ms: number) => `${Math.min(100, Math.max(0, (ms / total) * 100))}%`;
  const loaders = Object.entries(req.loaders ?? {});
  return (
    <div style={{ marginBottom: 8 }}>
      <div className="row" style={{ cursor: "default" }}>
        <span className="muted">{req.kind}</span>
        <span>{req.target}</span>
        <span className={req.error ? "err" : "muted"}>
          {req.status ?? "…"} {req.end !== undefined ? `${(req.end - req.start).toFixed(1)} ms` : "pending"}
          {req.error ? ` ${req.error}` : ""}
        </span>
        {loaders.length > 0 && (
          <span className="muted">
            {loaders.map(([id, ms]) => `${id}:${ms.toFixed(1)}ms`).join(" ")}
          </span>
        )}
      </div>
      <div className="bar-track">
        <div className={`bar ${req.error ? "failed" : ""}`} style={{ left: 0, width: pct((req.end ?? performance.now()) - req.start) }} />
      </div>
      {req.defers.map((d) => (
        <div key={d.id} className="bar-track" title={`defer #${d.id} ${d.ok ? "resolved" : `failed: ${d.error}`}`}>
          <div className={`bar defer ${d.ok ? "" : "failed"}`} style={{ left: 0, width: pct(d.at - req.start) }} />
        </div>
      ))}
    </div>
  );
}

/** Delays or rejects Defer[T] values on the client, to test Suspense fallbacks and error boundaries. */
const deferControls = { delayMs: 0, reject: false };
const DEFER_DELAYS_MS = [0, 500, 2000, 5000];

function deliverDefer(frame: DeferFrame, deliver: (frame: DeferFrame) => void): void {
  const out: DeferFrame =
    deferControls.reject && frame.ok
      ? { kind: "defer", id: frame.id, ok: false, error: "rejected by arc dev tools" }
      : frame;
  if (deferControls.delayMs > 0) setTimeout(() => deliver(out), deferControls.delayMs);
  else deliver(out);
}

function DeferControls() {
  const [delayMs, setDelayMs] = useState(deferControls.delayMs);
  const [reject, setReject] = useState(deferControls.reject);
  return (
    <>
      <label>
        Defer[T] delay
        <select
          value={delayMs}
          onChange={(e) => {
            deferControls.delayMs = Number(e.target.value);
            setDelayMs(deferControls.delayMs);
          }}
        >
          {DEFER_DELAYS_MS.map((ms) => (
            <option key={ms} value={ms}>{ms === 0 ? "none" : `+${ms} ms`}</option>
          ))}
        </select>
      </label>{" "}
      <label>
        <input
          type="checkbox"
          checked={reject}
          onChange={(e) => {
            deferControls.reject = e.target.checked;
            setReject(deferControls.reject);
          }}
        />
        reject Defer[T] values
      </label>
    </>
  );
}

function NetworkTab() {
  const requests = useRequests();
  return (
    <div>
      <div style={{ marginBottom: 8 }}>
        <button onClick={() => devTrace.clear()}>Clear</button> <DeferControls />{" "}
        <span className="muted">Blue: route loaders. Purple: Defer[T] values, measured from request start.</span>
      </div>
      {[...requests].reverse().map((req) => (
        <RequestRow key={req.id} req={req} />
      ))}
    </div>
  );
}

function ActionsTab({ manifest }: { manifest: Manifest | null }) {
  const { submitAction } = useRouterInternals();
  const actions = manifest?.actions ?? [];
  const [name, setName] = useState("");
  const [payload, setPayload] = useState("{}");
  const [result, setResult] = useState<string>("");
  const selected = actions.find((a) => a.name === name) ?? actions[0];
  const log = useRequests().filter((r) => r.kind === "action");

  // Start each action with the JSON of its Go input type's zero value.
  const example = selected?.inputExample;
  useEffect(() => {
    setPayload(JSON.stringify(example ?? {}, null, 2));
  }, [selected?.name, example]);

  const send = async () => {
    if (!selected) return;
    let input: unknown;
    try {
      input = JSON.parse(payload);
    } catch (err) {
      setResult(`Invalid JSON: ${err instanceof Error ? err.message : String(err)}`);
      return;
    }
    const res = await submitAction(selected.name, input);
    setResult(JSON.stringify(res, null, 2));
  };

  return (
    <div className="split">
      <div>
        {actions.length === 0 ? (
          <span className="muted">No actions registered.</span>
        ) : (
          <>
            <div style={{ marginBottom: 6 }}>
              <select value={selected?.name} onChange={(e) => setName(e.target.value)}>
                {actions.map((a) => (
                  <option key={a.name} value={a.name}>{a.name}</option>
                ))}
              </select>{" "}
              <SourceLink source={selected?.source} />
            </div>
            <div className="muted" style={{ marginBottom: 6 }}>
              {selected?.input} → {selected?.output}
            </div>
            <textarea value={payload} onChange={(e) => setPayload(e.target.value)} />
            <div style={{ margin: "6px 0" }}>
              <button onClick={() => void send()}>Send</button>
            </div>
            {result && <pre>{result}</pre>}
          </>
        )}
      </div>
      <div className="list">
        {[...log].reverse().map((req) => (
          <div key={req.id} style={{ marginBottom: 8 }}>
            <div className={req.error ? "err" : ""}>
              {req.target} {req.status ?? "…"} {req.end !== undefined ? `${(req.end - req.start).toFixed(1)} ms` : ""}
            </div>
            <pre>{stringifyData({ input: req.payload, output: req.result, error: req.error })}</pre>
          </div>
        ))}
      </div>
    </div>
  );
}

function headWarnings(head: ArcHead): string[] {
  const warnings: string[] = [];
  if (!head.title) warnings.push("No title. Return arc.Head{Title: ...} from arc.Meta.");
  if (!head.description) warnings.push("No description.");
  if (head.ogImage && !/^https?:\/\//.test(head.ogImage)) {
    warnings.push("ogImage is not an absolute URL. Social sites ignore relative image URLs.");
  }
  if (head.canonical && !/^https?:\/\//.test(head.canonical)) {
    warnings.push("canonical is not an absolute URL.");
  }
  if (head.ogUrl && !/^https?:\/\//.test(head.ogUrl)) {
    warnings.push("ogUrl is not an absolute URL.");
  }
  return warnings;
}

const CORE_HEAD_FIELDS = ["title", "description", "canonical", "ogTitle", "ogImage"] as const;
const EXTRA_HEAD_FIELDS = [
  "titleTemplate",
  "robots",
  "ogDescription",
  "ogType",
  "ogUrl",
  "twitterCard",
  "lang",
  "dir",
  "htmlClass",
] as const;

function HeadTab() {
  const { state } = useRouterInternals();
  const head = resolveHead(state.chain, state.headByID);
  const extraFields = EXTRA_HEAD_FIELDS.filter((k) => Boolean(head[k]));
  return (
    <div className="split">
      <div>
        <div className="kv">
          {CORE_HEAD_FIELDS.map((k) => (
            <React.Fragment key={k}>
              <span className="muted">{k}</span>
              <span>{head[k] ?? <span className="muted">—</span>}</span>
            </React.Fragment>
          ))}
          {extraFields.map((k) => (
            <React.Fragment key={k}>
              <span className="muted">{k}</span>
              <span>{head[k]}</span>
            </React.Fragment>
          ))}
          {head.meta && head.meta.length > 0 && (
            <>
              <span className="muted">meta</span>
              <span>{head.meta.length} custom tag{head.meta.length === 1 ? "" : "s"}</span>
            </>
          )}
          {head.links && head.links.length > 0 && (
            <>
              <span className="muted">links</span>
              <span>{head.links.length} link{head.links.length === 1 ? "" : "s"}</span>
            </>
          )}
          {head.jsonLd !== undefined && head.jsonLd !== null && (
            <>
              <span className="muted">jsonLd</span>
              <span>present</span>
            </>
          )}
        </div>
        {headWarnings(head).map((w) => (
          <div key={w} className="warn">{w}</div>
        ))}
      </div>
      <div className="card">
        {head.ogImage && <img src={head.ogImage} alt="" />}
        <div>
          <div>{head.ogTitle ?? head.title ?? "(no title)"}</div>
          <div className="muted">{head.ogDescription ?? head.description}</div>
        </div>
      </div>
    </div>
  );
}

function Snippet({ snippet }: { snippet: SourceSnippet }) {
  return (
    <pre className="snippet">
      {snippet.lines.map((text, i) => {
        const line = snippet.first + i;
        return (
          <span key={line} className={line === snippet.line ? "hl" : undefined}>
            <span className="ln">{line}</span>
            {text}
            {line === snippet.line ? "" : "\n"}
          </span>
        );
      })}
    </pre>
  );
}

function Overlay({ error, onClose }: { error: ArcError; onClose: () => void }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const where = error.route
    ? `route ${error.route}`
    : error.action
      ? `action ${error.action}`
      : error.query
        ? `query ${error.query}`
        : "";
  return (
    <div className="overlay" onClick={onClose}>
      <div className="box" onClick={(e) => e.stopPropagation()}>
        <h1>{error.message}</h1>
        <div className="muted" style={{ marginBottom: 8 }}>
          {error.status ? `HTTP ${error.status} ` : ""}
          {where} <SourceLink source={error.source} />
        </div>
        {error.location && (
          <div className="muted" style={{ marginBottom: 8 }}>
            panicked at <SourceLink source={error.location} />
          </div>
        )}
        {error.snippet && <Snippet snippet={error.snippet} />}
        {error.stack && <pre>{error.stack}</pre>}
        <div className="muted" style={{ marginTop: 8 }}>Press Esc or click outside to close.</div>
      </div>
    </div>
  );
}

function isClientStatusError(err: ArcError | null): boolean {
  return Boolean(
    err &&
      err.status !== undefined &&
      err.status >= 400 &&
      err.status < 500 &&
      !err.stack &&
      !err.snippet
  );
}

function ArcDevTools() {
  const { state, dismissErrors } = useRouterInternals();
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<Tab>("routes");
  const manifest = useManifest(state.dev?.generation);

  const overlayError: ArcError | null = state.buildError
    ? { message: "Go build failed", stack: state.buildError }
    : isClientStatusError(state.error)
      ? null
      : state.error;

  return (
    <ShadowRoot>
      {overlayError && <Overlay error={overlayError} onClose={dismissErrors} />}
      {open ? (
        <div className="panel">
          <div className="tabs">
            {(["routes", "network", "actions", "head"] as const).map((t) => (
              <button key={t} className={t === tab ? "active" : ""} onClick={() => setTab(t)}>
                {t}
              </button>
            ))}
            <span className="spacer" />
            <span className="muted">{state.url}</span>
            <button onClick={() => setOpen(false)}>close</button>
          </div>
          <div className="body">
            {tab === "routes" && <RoutesTab manifest={manifest} />}
            {tab === "network" && <NetworkTab />}
            {tab === "actions" && <ActionsTab manifest={manifest} />}
            {tab === "head" && <HeadTab />}
          </div>
        </div>
      ) : (
        <button className="toggle" onClick={() => setOpen(true)} title="arc dev tools">
          arc{overlayError && <span className="dot" />}
        </button>
      )}
    </ShadowRoot>
  );
}

interface RenderBoundaryProps {
  resetKey: string;
  onError: (error: ArcError) => void;
  children: React.ReactNode;
}

interface RenderBoundaryState {
  failed: boolean;
  resetKey: string;
}

/** Catches render errors so the dev tools stay mounted and can show them. */
class RenderBoundary extends React.Component<RenderBoundaryProps, RenderBoundaryState> {
  state: RenderBoundaryState = { failed: false, resetKey: this.props.resetKey };

  static getDerivedStateFromError(): Partial<RenderBoundaryState> {
    return { failed: true };
  }

  static getDerivedStateFromProps(
    props: RenderBoundaryProps,
    state: RenderBoundaryState
  ): Partial<RenderBoundaryState> | null {
    return props.resetKey === state.resetKey ? null : { failed: false, resetKey: props.resetKey };
  }

  componentDidCatch(error: DeferError, info: React.ErrorInfo): void {
    // A failed Defer[T] value read with use() carries the Go failure details.
    this.props.onError(error.arc ? { ...error.arc } : { message: error.message, stack: info.componentStack ?? error.stack });
  }

  render(): React.ReactNode {
    return this.state.failed ? null : this.props.children;
  }
}

function DevRoot({ children }: { children: React.ReactNode }) {
  const { state, setError } = useRouterInternals();
  return (
    <>
      <RenderBoundary resetKey={String(state.revision)} onError={setError}>
        {children}
      </RenderBoundary>
      <ArcDevTools />
    </>
  );
}

function trace(kind: DevTraceKind, target: string, payload?: unknown): DevTrace {
  const req = devTrace.start(kind, target, payload);
  return {
    get ended() {
      return req.end !== undefined;
    },
    update: (patch) => devTrace.update(req, patch),
    defer: (frame, at) => devTrace.defer(req, frame, at),
  };
}

registerDevTools({ Root: DevRoot, trace, deliverDefer });
