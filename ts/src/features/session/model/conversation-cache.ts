import type { SessionEvent } from "#gen/cxz/session_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { ref } from "#src/shared/api/connection.ts";
import { Code, ConnectError } from "@connectrpc/connect";
import { SessionHistory, type HistoryPage } from "./session-history";
import { alive, STREAM_STALL_MS } from "#src/shared/api/stream-deadline.ts";
import { mergeEvents, pendingAfter } from "./journal";
import { mergeMetadata } from "./session-metadata";
import { isPermissionMode } from "./session-permission";
import { advanceTurn, snapshotTurn, type TurnProgress } from "./turn-progress";
import type { ConversationLoad } from "../conversation/conversation-loading";
import type { TranscriptViewport } from "../conversation/virtual-messages";
import { CachedSessionAux } from "./session-aux-cache";
import { operationHealth } from "#src/shared/errors/client-errors.ts";

export const MAX_IDLE_CONVERSATIONS = 8;
export const MAX_CONVERSATION_BYTES = 8 << 20;
export const MAX_IDLE_CONVERSATION_BYTES = 32 << 20;
type Update<T> = T | ((old: T) => T);
type Client = Pick<Connection, "sessions" | "clientId" | "attention"> &
  Partial<Pick<Connection, "errors" | "baseUrl">>;
export type ConversationSnapshot = {
  events: SessionEvent[];
  metadata: SessionEvent[];
  pending: SessionEvent[];
  gap: boolean;
  status: string;
  loading?: ConversationLoad;
  executionState: string;
  turn: TurnProgress;
  queued: string;
  /** The saved policy; empty until a run has recorded one. */
  permissionMode: string;
};
const empty = (): ConversationSnapshot => ({
  events: [],
  metadata: [],
  pending: [],
  gap: false,
  status: "Connecting…",
  loading: { stage: "session" },
  executionState: "",
  turn: { runId: "", active: false },
  queued: "",
  permissionMode: "",
});
export const eventBytes = (e: SessionEvent) => {
  const tool = e.toolSummary,
    response = e.response;
  const toolChars = tool
    ? tool.name.length +
      tool.shell.length +
      tool.command.length +
      tool.state.length +
      tool.mcpServer.length +
      tool.files.reduce(
        (n, file) =>
          n +
          file.path.length +
          file.movePath.length +
          file.action.length +
          file.measure.length +
          64,
        0,
      )
    : 0;
  const responseChars = response
    ? response.model.length +
      response.effort.length +
      response.modelSource.length +
      response.effortSource.length +
      response.turnId.length +
      response.phase.length
    : 0;
  return (
    2 *
      (e.kind.length +
        e.text.length +
        e.runId.length +
        e.requestId.length +
        toolChars +
        responseChars) +
    e.payload.byteLength +
    (response?.completionJson.byteLength ?? 0) +
    128
  );
};
function bounded(
  rows: SessionEvent[],
  edge: "older" | "newer" = "newer",
  anchor?: string,
) {
  let size = 0;
  let count = 0;
  const step = edge === "older" ? 1 : -1;
  for (
    let i = step === 1 ? 0 : rows.length - 1;
    i >= 0 && i < rows.length;
    i += step
  ) {
    const bytes = eventBytes(rows[i]);
    if (count && size + bytes > MAX_CONVERSATION_BYTES) break;
    size += bytes;
    count++;
  }
  if (count === rows.length) return rows;
  let start = edge === "older" ? 0 : rows.length - count;
  let end = start + count;
  const at = anchor ? rows.findIndex((e) => e.seq.toString() === anchor) : -1;
  if (at >= 0 && (at < start || at >= end)) {
    // A large page must not replace the message currently being read. Keep a
    // contiguous window around it, reserving context on the other side before
    // spending the remaining budget towards the requested history edge.
    start = at;
    end = at + 1;
    size = eventBytes(rows[at]);
    const extend = (direction: number, budget: number) => {
      while (direction < 0 ? start > 0 : end < rows.length) {
        const bytes = eventBytes(rows[direction < 0 ? start - 1 : end]);
        if (size + bytes > budget) break;
        size += bytes;
        if (direction < 0) start--;
        else end++;
      }
    };
    extend(step, size + Math.max(0, MAX_CONVERSATION_BYTES - size) / 4);
    extend(-step, MAX_CONVERSATION_BYTES);
    extend(step, MAX_CONVERSATION_BYTES);
  }
  return rows.slice(start, end);
}

// A connection owns data and the native stream; a React view only subscribes.
// Neither the journal nor provider payloads are written to browser storage.
export class CachedConversation {
  private state = empty();
  private listeners = new Set<() => void>();
  private eventListeners = new Set<(event: SessionEvent) => void>();
  private reconnectListeners = new Set<() => void>();
  private controller?: AbortController;
  private timer?: ReturnType<typeof setTimeout>;
  private stopped = false;
  private paused = false;
  private started = false;
  private ready = false;
  // The loading attempt belongs to its original waiting view, including retries
  // after navigation. Once data is ready, later stream failures alert normally.
  private attendedLoad = false;
  private cursor = 0n;
  private identity = "";
  private notificationFrame?: number;
  private notificationQueued = false;
  readonly history: SessionHistory;
  readonly aux: CachedSessionAux;
  readonly latestSeq = { current: 0n };
  readonly newest = { current: { anchor: 0n, through: 0n } };
  readonly floor = { current: 0n };
  readonly detached = { current: false };
  readonly follow = { current: true };
  readonly latestTravel = { current: { shown: false, distance: 0 } };
  readonly viewport: TranscriptViewport = {
    sizes: new Map(),
    knots: new Map(),
    width: 0,
    anchor: null,
  };
  preceding?: { before: bigint; through: bigint; event?: SessionEvent };
  private tail: SessionEvent[] = [];
  // A cursor over row versions, which is not the record cursor: a row is
  // published again when a later record corrects it.
  private rowCursor = 0n;
  constructor(
    private client: Client,
    readonly id: string,
    private changed: () => void,
  ) {
    this.history = new SessionHistory(
      client.sessions,
      id,
      client.clientId,
      client,
    );
    this.aux = new CachedSessionAux(client.sessions, id, changed);
  }
  snapshot = () => this.state;
  get attendedLoading() {
    return this.attendedLoad && !this.ready;
  }
  get viewed() {
    return this.listeners.size > 0 || this.aux.viewed;
  }
  get active() {
    return (
      this.aux.active ||
      this.state.turn.active ||
      this.state.pending.length > 0 ||
      ["working", "running", "waiting_input", "waiting"].includes(
        this.state.executionState,
      )
    );
  }
  get bytes() {
    return [
      ...new Set([
        ...this.state.events,
        ...this.tail,
        ...this.state.metadata,
        ...this.state.pending,
      ]),
    ].reduce((n, e) => n + eventBytes(e), this.aux.bytes);
  }
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    if (!this.ready) this.attendedLoad = true;
    if (this.paused && !this.stopped) this.resume();
    else if (!this.started && !this.stopped) {
      this.started = true;
      void this.connect();
    }
    return () => {
      this.listeners.delete(listener);
      if (!this.listeners.size && this.notificationFrame !== undefined) {
        cancelAnimationFrame(this.notificationFrame);
        this.notificationFrame = undefined;
        this.notificationQueued = false;
      }
      this.changed();
    };
  };
  onEvent(listener: (event: SessionEvent) => void) {
    this.eventListeners.add(listener);
    return () => {
      this.eventListeners.delete(listener);
    };
  }
  onReconnect(listener: () => void) {
    this.reconnectListeners.add(listener);
    return () => {
      this.reconnectListeners.delete(listener);
    };
  }
  private patch(patch: Partial<ConversationSnapshot>) {
    if (
      this.stopped ||
      !Object.entries(patch).some(
        ([key, value]) =>
          this.state[key as keyof ConversationSnapshot] !== value,
      )
    )
      return;
    this.state = { ...this.state, ...patch };
    if (this.listeners.size && !this.notificationQueued) {
      // Live bursts should paint once per frame; hidden conversations keep
      // receiving data without scheduling any React/DOM work.
      this.notificationQueued = true;
      const notify = () => {
        this.notificationQueued = false;
        this.notificationFrame = undefined;
        if (!this.stopped) for (const listener of this.listeners) listener();
      };
      if (typeof requestAnimationFrame === "function")
        this.notificationFrame = requestAnimationFrame(notify);
      else queueMicrotask(notify);
    }
    // The registry only sweeps on release/completion, not for every token.
  }
  setEvents = (
    update: Update<SessionEvent[]>,
    edge: "older" | "newer" = "newer",
  ) => {
    const rows =
      typeof update === "function" ? update(this.state.events) : update;
    const boundedEvents = bounded(
      rows,
      edge,
      this.follow.current ? undefined : this.viewport.anchor?.id,
    );
    const previous = this.state.events;
    const events =
      boundedEvents.length === previous.length &&
      boundedEvents.every((event, i) => event === previous[i])
        ? previous
        : boundedEvents;
    if (events !== rows && edge === "older") this.detached.current = true;
    this.patch({ events });
  };
  setMetadata = (update: Update<SessionEvent[]>) =>
    this.patch({
      metadata:
        typeof update === "function" ? update(this.state.metadata) : update,
    });
  setPending = (update: Update<SessionEvent[]>) =>
    this.patch({
      pending:
        typeof update === "function" ? update(this.state.pending) : update,
    });
  setQueued = (update: Update<string>) =>
    this.patch({
      queued: typeof update === "function" ? update(this.state.queued) : update,
    });
  rememberPage(page: HistoryPage) {
    this.setMetadata((old) => mergeMetadata(old, page.metadata));
    const first = page.events[0]?.seq,
      last = page.events.at(-1)?.seq;
    if (first !== undefined) {
      if (!page.hasOlder) this.floor.current = first - 1n;
      this.preceding = {
        before: first,
        through: page.events.find((e) => e.kind === "input")?.seq ?? last! + 1n,
        event: page.precedingInput,
      };
    }
    if (last !== undefined && !page.hasNewer) {
      this.newest.current = { anchor: last, through: page.snapshotSeq };
      this.tail = bounded(page.events);
    }
  }
  latestPage(): HistoryPage | undefined {
    if (!this.ready || this.newest.current.through < this.latestSeq.current)
      return;
    return {
      events: this.tail,
      metadata: this.state.metadata,
      snapshotSeq: this.latestSeq.current,
      hasOlder: (this.tail[0]?.seq ?? 0n) > this.floor.current + 1n,
      hasNewer: false,
    };
  }
  /**
   * receive takes a record, which is what the session *is*: what it is doing
   * and what it is waiting for. Rows do not arrive here -- see [receiveRow] --
   * because a record is not a row, and deciding which records make one is the
   * runtime's job rather than this client's.
   */
  private receive(e: SessionEvent) {
    this.client.attention.event(this.id, e);
    for (const listener of this.eventListeners) listener(e);
    const patch: Partial<ConversationSnapshot> = {
      turn: advanceTurn(this.state.turn, e, true),
      metadata: mergeMetadata(this.state.metadata, [e]),
      pending: pendingAfter(this.state.pending, [e]),
    };
    if (e.kind === "state") patch.executionState = e.text;
    if (e.kind === "queued") patch.queued = e.text;
    if (e.kind === "input" && this.state.queued === e.text) patch.queued = "";
    if (isPermissionMode(e)) patch.permissionMode = e.text;
    this.cursor = e.seq > this.cursor ? e.seq : this.cursor;
    if (this.cursor > this.latestSeq.current)
      this.latestSeq.current = this.cursor;
    this.newest.current = {
      anchor: this.tail.at(-1)?.seq ?? 0n,
      through: this.cursor,
    };
    const wasActive = this.active;
    this.patch(patch);
    if (wasActive && !this.active) this.changed();
  }
  /**
   * receiveRow takes a row of the conversation, already reduced. A row arrives
   * again when it is corrected -- a response gains its turn's metrics, a tool
   * completes -- and replacing by seq is the whole of handling that, because
   * [mergeEvents] is keyed by seq and the later write wins.
   */
  private receiveRow(e: SessionEvent) {
    this.tail = bounded(mergeEvents(this.tail, [e]));
    const patch: Partial<ConversationSnapshot> = {};
    if (!this.detached.current) {
      const next = bounded(mergeEvents(this.state.events, [e]));
      if (
        !this.follow.current &&
        this.state.events.some((row) => row.seq < (next[0]?.seq ?? 0n))
      )
        this.detached.current = true;
      else patch.events = next;
    }
    this.newest.current = {
      anchor: this.tail.at(-1)?.seq ?? 0n,
      through: this.cursor,
    };
    const wasActive = this.active;
    this.patch(patch);
    if (wasActive && !this.active) this.changed();
  }
  private async connect() {
    if (this.stopped || this.paused) return;
    // Retire the previous attempt here rather than when it ended, so its last
    // frames are applied and its loops do not outlive it.
    this.controller?.abort();
    const request = new AbortController();
    this.controller = request;
    const signal = request.signal;
    this.patch({
      status: "Connecting…",
      ...(!this.ready
        ? { loading: { stage: "session" } as ConversationLoad }
        : {}),
    });
    try {
      const session = await this.client.sessions.get(
        { ref: ref(this.id), select: { all: true } },
        { signal },
      );
      if (signal.aborted) return;
      const identity = Array.from(session.id).join("-");
      const snapshotSeq = session.status?.lastSeq ?? 0n;
      const identityChanged = !!this.identity && this.identity !== identity;
      let journalReset = false;
      // Catalog status can lag the native stream. Only the journal's own
      // snapshot fence proves a reset; a stale LastSeq must not erase a cache.
      if (!identityChanged && this.ready && snapshotSeq < this.cursor) {
        const fence = await this.history.snapshot(signal);
        if (signal.aborted) return;
        journalReset = fence < this.cursor;
      }
      if (identityChanged || journalReset) {
        this.aux.reset();
        this.cursor = 0n;
        this.ready = false;
        this.attendedLoad = this.listeners.size > 0;
        this.tail = [];
        this.rowCursor = 0n;
        this.latestSeq.current = 0n;
        this.floor.current = 0n;
        this.detached.current = false;
        this.follow.current = true;
        this.preceding = undefined;
        this.viewport.sizes.clear();
        this.viewport.knots.clear();
        this.viewport.anchor = null;
        this.patch({ ...empty(), loading: { stage: "history" } });
      }
      this.identity = identity;
      this.latestSeq.current =
        snapshotSeq > this.latestSeq.current
          ? snapshotSeq
          : this.latestSeq.current;
      let loaded: SessionEvent[] = [];
      // Rows for the display list, and the records the catch-up walked, which
      // are two different things and were one before the row stream existed.
      let caught: SessionEvent[] = [];
      const catalogBehind = this.ready && snapshotSeq < this.cursor;
      let pending = catalogBehind
        ? this.state.pending
        : (session.status?.pending ?? []);
      let cursor = this.cursor;
      if (!this.ready) {
        this.patch({ loading: { stage: "history" } });
        const page = await this.history.page({ snapshotSeq }, signal);
        if (signal.aborted) return;
        this.rememberPage(page);
        loaded = page.events;
        cursor = page.snapshotSeq;
        // Resume the row stream from the page's fence rather than from zero. A
        // row already in this page still arrives again if a later record
        // corrects it, because the correction is published at that record.
        this.rowCursor = page.snapshotSeq;
      } else {
        for (const listener of this.reconnectListeners) listener();
      }
      let turn = catalogBehind
        ? this.state.turn
        : snapshotTurn(session.status, loaded, this.state.turn);
      let executionState = catalogBehind
        ? this.state.executionState
        : (session.status?.state ?? "");
      let queued = catalogBehind
        ? this.state.queued
        : (session.status?.queued ?? "");
      let permissionMode = catalogBehind
        ? this.state.permissionMode
        : (session.status?.permissionMode ?? "");
      // Get is a catalog snapshot and may trail the journal. Settle native
      // control events before exposing pending requests, rather than briefly
      // opening historical approvals while Events catches up. Transcript rows
      // are display projections; they can omit approval_resolved entirely.
      let after = this.ready
        ? cursor
        : snapshotSeq < cursor
          ? snapshotSeq
          : cursor;
      for (;;) {
        const page = await this.history.nativePage(after, signal);
        if (signal.aborted) return;
        this.setMetadata((old) => mergeMetadata(old, page.events));
        // A number that is not there says nothing: records are removed one by
        // one, each by its own limit. The boundary marker says the conversation
        // up to it is gone, which is what this cache was still showing.
        if (after > 0n && page.events[0]?.kind === "history_trimmed")
          this.patch({ gap: true });
        pending = pendingAfter(pending, page.events, snapshotSeq);
        for (const e of page.events) {
          if (e.seq <= snapshotSeq) continue;
          turn = advanceTurn(turn, e, true);
          if (e.kind === "state") executionState = e.text;
          if (e.kind === "queued") queued = e.text;
          if (e.kind === "input" && e.text === queued) queued = "";
          if (isPermissionMode(e)) permissionMode = e.text;
        }
        const next = page.events.at(-1)?.seq ?? after;
        if (next <= after) break;
        // Records settle what the session is doing and what bodies a running
        // tool has produced. They are not added to the display list: the rows
        // for everything past the snapshot arrive on the row stream below.
        caught = mergeEvents(caught, page.events);
        cursor = next > cursor ? next : cursor;
        after = next;
      }
      this.cursor = cursor;
      this.latestSeq.current =
        this.cursor > this.latestSeq.current
          ? this.cursor
          : this.latestSeq.current;
      this.tail = bounded(mergeEvents(this.tail, loaded));
      for (const e of caught) {
        if (this.ready) this.client.attention.event(this.id, e);
        for (const listener of this.eventListeners) listener(e);
      }
      const wasActive = this.active;
      this.patch({
        pending,
        events: this.detached.current
          ? this.state.events
          : bounded(mergeEvents(this.state.events, loaded)),
        executionState,
        turn,
        queued,
        permissionMode,
        loading: undefined,
        status: "Live",
      });
      this.ready = true;
      this.newest.current = {
        anchor: this.tail.at(-1)?.seq ?? 0n,
        through: this.cursor,
      };
      if (wasActive && !this.active) this.changed();
      if (signal.aborted) return;
      // Two streams, each with one job. Events carries records: what the
      // session is doing, what it is waiting for, and the replay cursor. Rows
      // carries the conversation as it reads. Neither derives the other's
      // answer, which is the point -- this client used to reduce records into
      // rows itself, and so did the TUI, over two shapes that had to agree.
      // See cxz#155.
      // Raced rather than awaited together: a conversation with one dead stream
      // is a broken conversation, so whichever ends first reconnects both.
      // Awaiting both would mean an Events that ended is never noticed while
      // Rows is still open. The surviving stream is not cancelled here -- the
      // next connect retires it -- because frames already in flight are worth
      // applying, and a reader that drops them shows less than it was sent.
      // A race only catches a stream that ends or throws, never one that goes
      // quiet while open. So each stream reports its own silence: the runtime
      // heartbeats an idle one, and reading it with a deadline turns that
      // silence into the failure a reconnect already handles. See cxz#188 for
      // the row stream and cxz#191 for this one.
      await Promise.race([
        (async () => {
          const records = alive(
            this.client.sessions.events(
              {
                ref: ref(this.id),
                afterSeq: this.cursor,
                clientId: this.client.clientId,
              },
              { signal },
            ),
            (e) => e.heartbeat,
            STREAM_STALL_MS,
            "The session stream stopped responding.",
            operationHealth(
              this.client.errors,
              JSON.stringify([
                this.client.baseUrl,
                "stream-health",
                this.id,
                "events",
              ]),
              {
                connection: this.client.baseUrl,
                method: "cxz.SessionService/Events",
                target: `Session: ${this.id}`,
                origin: { kind: "runtime", operation: "conversation-stream" },
                subject: { kind: "session", runtimeId: this.id },
              },
              signal,
            ),
          );
          for await (const e of records) {
            if (signal.aborted) return;
            this.receive(e);
          }
        })(),
        (async () => {
          for await (const row of this.history.rows(this.rowCursor, signal)) {
            if (signal.aborted) return;
            this.rowCursor =
              row.updated > this.rowCursor ? row.updated : this.rowCursor;
            this.receiveRow(row.event);
          }
        })(),
      ]);
    } catch (error) {
      if (this.stopped || this.paused || this.controller !== request) return;
      this.patch({
        status: `Disconnected · retrying: ${String(error)}`,
        ...(!this.ready
          ? {
              loading: {
                stage: "retrying",
                error: String(error),
              } as ConversationLoad,
            }
          : {}),
      });
      if (ConnectError.from(error).code === Code.NotFound) {
        this.patch({
          executionState: "stopped",
          pending: [],
          turn: { runId: this.state.turn.runId, active: false },
        });
        this.pause();
        this.changed();
        return;
      }
    } finally {
      if (!this.stopped && !this.paused && this.controller === request)
        this.timer = setTimeout(() => void this.connect(), 2000);
    }
  }
  reconnect() {
    this.aux.reconnect();
    if (this.started && !this.paused) this.controller?.abort();
  }
  pause() {
    this.aux.pause();
    this.paused = true;
    this.controller?.abort();
    clearTimeout(this.timer);
  }
  resume() {
    this.aux.resume();
    if (this.paused && !this.stopped) {
      this.paused = false;
      if (this.started) void this.connect();
    }
  }
  dispose() {
    this.aux.dispose();
    this.stopped = true;
    this.pause();
    if (this.notificationFrame !== undefined)
      cancelAnimationFrame(this.notificationFrame);
    this.notificationFrame = undefined;
    this.listeners.clear();
    this.eventListeners.clear();
    this.reconnectListeners.clear();
    this.state = empty();
    this.tail = [];
    this.viewport.sizes.clear();
    this.viewport.knots.clear();
  }
}

export class ConversationCache {
  private entries = new Map<string, CachedConversation>();
  private owners = 0;
  constructor(private client: Client) {}
  get(id: string) {
    let entry = this.entries.get(id);
    if (!entry) {
      entry = new CachedConversation(this.client, id, () => this.sweep());
      this.entries.set(id, entry);
    } else {
      this.entries.delete(id);
      this.entries.set(id, entry);
    }
    return entry;
  }
  attendsLoading(id: string) {
    return this.entries.get(id)?.attendedLoading ?? false;
  }
  private sweep() {
    let idle = [...this.entries.values()].filter((e) => !e.viewed && !e.active);
    let bytes = idle.reduce((n, e) => n + e.bytes, 0);
    while (
      idle.length > MAX_IDLE_CONVERSATIONS ||
      (idle.length > 0 && bytes > MAX_IDLE_CONVERSATION_BYTES)
    ) {
      const entry = idle.shift()!;
      bytes -= entry.bytes;
      this.delete(entry.id);
    }
  }
  delete(id: string) {
    this.entries.get(id)?.dispose();
    this.entries.delete(id);
  }
  private reconnect = () => {
    for (const e of this.entries.values()) e.reconnect();
  };
  private visible = () => {
    if (document.visibilityState === "visible") this.reconnect();
  };
  mount() {
    if (++this.owners === 1) {
      for (const entry of this.entries.values()) entry.resume();
      window.addEventListener("offline", this.reconnect);
      window.addEventListener("online", this.reconnect);
      document.addEventListener("visibilitychange", this.visible);
    }
    return () => {
      if (--this.owners !== 0) return;
      window.removeEventListener("offline", this.reconnect);
      window.removeEventListener("online", this.reconnect);
      document.removeEventListener("visibilitychange", this.visible);
      for (const entry of this.entries.values()) entry.pause();
    };
  }
  dispose() {
    globalThis.window?.removeEventListener("offline", this.reconnect);
    globalThis.window?.removeEventListener("online", this.reconnect);
    globalThis.document?.removeEventListener("visibilitychange", this.visible);
    for (const entry of this.entries.values()) entry.dispose();
    this.entries.clear();
  }
}
