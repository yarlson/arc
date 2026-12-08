export type TrackedPromise<T = unknown> = Promise<T> & {
  status?: "pending" | "fulfilled" | "rejected";
  value?: T;
  reason?: Error;
};

export interface DeferFrame {
  kind: "defer";
  id: number;
  ok: boolean;
  value?: unknown;
  error?: string;
  /** Failure details. The Go server sends them only in dev mode. */
  dev?: { message: string; route?: string; source?: string; stack?: string };
}

/** The rejection of a deferred value. In dev mode, `arc` holds the Go failure details. */
export type DeferError = Error & { arc?: NonNullable<DeferFrame["dev"]> };

export class DeferStore {
  private entries = new Map<
    number,
    {
      promise: TrackedPromise<unknown>;
      resolve: (value: unknown) => void;
      reject: (err: Error) => void;
      settled: boolean;
    }
  >();

  get(id: number): TrackedPromise<unknown> {
    let entry = this.entries.get(id);
    if (!entry) {
      let resolve!: (value: unknown) => void;
      let reject!: (err: Error) => void;
      const promise = new Promise<unknown>((res, rej) => {
        resolve = res;
        reject = rej;
      }) as TrackedPromise<unknown>;
      promise.status = "pending";
      entry = { promise, resolve, reject, settled: false };
      this.entries.set(id, entry);
    }
    return entry.promise;
  }

  push(frame: DeferFrame): void {
    if (frame.ok) {
      this.resolve(frame.id, frame.value);
    } else {
      this.reject(frame.id, frame.error || "deferred load failed", frame.dev);
    }
  }

  private failEntry(
    entry: { promise: TrackedPromise<unknown>; reject: (err: Error) => void },
    err: Error
  ): void {
    entry.promise.status = "rejected";
    entry.promise.reason = err;
    entry.promise.catch(() => {});
    entry.reject(err);
  }

  resolve(id: number, value: unknown): void {
    this.get(id);
    const entry = this.entries.get(id)!;
    if (entry.settled) return;
    entry.settled = true;

    const revived = reviveData(value, this);
    if (revived instanceof Promise) {
      if (revived === entry.promise) {
        this.failEntry(entry, new Error("circular defer reference"));
        return;
      }
      const tracked = revived as TrackedPromise<unknown>;
      if (tracked.status === "fulfilled") {
        entry.promise.status = "fulfilled";
        entry.promise.value = tracked.value;
        entry.resolve(tracked.value);
        return;
      }
      if (tracked.status === "rejected") {
        this.failEntry(entry, tracked.reason ?? new Error("deferred load failed"));
        return;
      }
      revived.then(
        (v) => {
          entry.promise.status = "fulfilled";
          entry.promise.value = v;
          entry.resolve(v);
        },
        (err) => {
          this.failEntry(entry, err instanceof Error ? err : new Error(String(err)));
        }
      );
      return;
    }

    entry.promise.status = "fulfilled";
    entry.promise.value = revived;
    entry.resolve(revived);
  }

  /** Rejects the value. `detail` (dev mode only) stays on the error as `arc`. */
  reject(id: number, message: string, detail?: DeferFrame["dev"]): void {
    this.get(id);
    const entry = this.entries.get(id)!;
    if (entry.settled) return;
    entry.settled = true;
    const err: DeferError = Object.assign(new Error(message), detail ? { arc: detail } : {});
    this.failEntry(entry, err);
  }
}

export function reviveData(value: unknown, store: DeferStore): unknown {
  if (value === null || typeof value !== "object" || value instanceof Promise) return value;
  if (Array.isArray(value)) return value.map((item) => reviveData(item, store));
  const record = value as Record<string, unknown>;
  const keys = Object.keys(record);
  if (keys.length === 1 && keys[0] === "$defer" && typeof record.$defer === "number") {
    return store.get(record.$defer);
  }
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(record)) {
    out[k] = reviveData(v, store);
  }
  return out;
}
