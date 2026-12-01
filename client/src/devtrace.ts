import type { DeferFrame } from "./defer.js";

export type DevRequestKind = "document" | "navigation" | "revalidate" | "action";

/** One server round trip as recorded for the dev tools. Times are performance.now() milliseconds. */
export interface DevRequest {
  id: number;
  kind: DevRequestKind;
  target: string;
  start: number;
  end?: number;
  status?: number;
  error?: string;
  payload?: unknown;
  result?: unknown;
  loaders?: Record<string, number>;
  defers: { id: number; at: number; ok: boolean; error?: string }[];
}

const MAX_REQUESTS = 100;
let nextID = 1;
let requests: DevRequest[] = [];
const listeners = new Set<() => void>();

function changed(): void {
  requests = [...requests];
  for (const listener of listeners) listener();
}

/** Records requests while the server runs in dev mode. Only the dev tools use it. */
export const devTrace = {
  start(kind: DevRequestKind, target: string, payload?: unknown): DevRequest {
    const req: DevRequest = { id: nextID++, kind, target, start: performance.now(), payload, defers: [] };
    requests = [...requests.slice(-(MAX_REQUESTS - 1)), req];
    changed();
    return req;
  },
  update(req: DevRequest, patch: Partial<DevRequest>): void {
    Object.assign(req, patch);
    changed();
  },
  defer(req: DevRequest, frame: DeferFrame, at = performance.now()): void {
    req.defers.push({ id: frame.id, at, ok: frame.ok, error: frame.error });
    changed();
  },
  list(): DevRequest[] {
    return requests;
  },
  clear(): void {
    requests = [];
    changed();
  },
  subscribe(listener: () => void): () => void {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  },
};
