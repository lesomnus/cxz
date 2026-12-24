import { useMemo, useSyncExternalStore } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { key } from "@lesomnus/payday/store";
import { SNAPSHOT_DEADLINE_MS } from "./resource-inventory";
import { readBy, release } from "./stream-deadline";

type Frame<T> = { items: readonly { id: Uint8Array; value?: T }[] };
type Snapshot<T> = {
  /** Absent until the first answer. */
  rows?: readonly T[];
  error?: unknown;
  /** The Manager is older than what is watched. */
  unsupported: boolean;
};

/**
 * Everything a Watch without filters tells of, for as long as somebody looks.
 * The first message of each stream is all there is, so opening another one is
 * also how a lost one is put right.
 */
export class WatchedRows<T extends { id: Uint8Array }> {
  private state: Snapshot<T> = { unsupported: false };
  private rows = new Map<string, T>();
  private listeners = new Set<() => void>();
  private stop?: AbortController;

  constructor(
    private readonly open: (signal: AbortSignal) => AsyncIterable<Frame<T>>,
  ) {}

  snapshot = () => this.state;
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    if (!this.stop) {
      this.stop = new AbortController();
      void this.follow(this.stop.signal);
    }
    return () => {
      this.listeners.delete(listener);
      if (this.listeners.size) return;
      this.stop?.abort();
      this.stop = undefined;
    };
  };
  /** What a change answered with, shown without waiting to be told of it. */
  apply = (id: Uint8Array, value?: T) => {
    if (!this.state.rows) return;
    this.put([{ id, value }]);
    this.publish({ ...this.state, rows: [...this.rows.values()] });
  };

  private put(items: Frame<T>["items"]) {
    for (const { id, value } of items) {
      if (value) this.rows.set(key(id), value);
      else this.rows.delete(key(id));
    }
  }
  private publish(state: Snapshot<T>) {
    this.state = state;
    for (const listener of this.listeners) listener();
  }

  private async follow(signal: AbortSignal) {
    for (let retry = 0; !signal.aborted; retry++) {
      const attempt = new AbortController();
      const abort = () => attempt.abort();
      signal.addEventListener("abort", abort, { once: true });
      try {
        const stream = this.open(attempt.signal)[Symbol.asyncIterator]();
        try {
          for (let first = true; ; first = false) {
            const next = await (first
              ? readBy(stream.next(), SNAPSHOT_DEADLINE_MS, "No answer.")
              : stream.next());
            if (signal.aborted) return;
            if (next.done) break;
            retry = 0;
            if (first) this.rows.clear();
            this.put(next.value.items);
            this.publish({ rows: [...this.rows.values()], unsupported: false });
          }
        } finally {
          release(stream);
        }
      } catch (error) {
        if (signal.aborted) return;
        if (ConnectError.from(error).code === Code.Unimplemented) {
          this.publish({ unsupported: true });
          return;
        }
        this.publish({ ...this.state, error });
      } finally {
        attempt.abort();
        signal.removeEventListener("abort", abort);
      }
      await pause(Math.min(30_000, 500 * 2 ** Math.min(retry, 6)), signal);
    }
  }
}

function pause(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    const done = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    signal.addEventListener("abort", done, { once: true });
    if (signal.aborted) done();
  });
}

/** `open` has to keep its identity for as long as it opens the same. */
export function useWatchedRows<T extends { id: Uint8Array }>(
  open: (signal: AbortSignal) => AsyncIterable<Frame<T>>,
) {
  const rows = useMemo(() => new WatchedRows(open), [open]);
  return {
    ...useSyncExternalStore(rows.subscribe, rows.snapshot),
    apply: rows.apply,
  };
}
