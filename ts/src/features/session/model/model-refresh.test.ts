import { create } from "@bufbuild/protobuf";
import { afterEach, expect, it, vi } from "vitest";
import { SessionEventSchema, type SessionEvent } from "#gen/cxz/session_pb";
import {
  SessionModelsReplySchema,
  SessionRefSchema,
} from "#gen/cxz/session_svc_pb";
import { refreshModels } from "./model-refresh";

afterEach(() => vi.useRealTimers());

const ref = create(SessionRefSchema, {
  key: { case: "runtimeId", value: "session" },
});
const event = (seq: bigint, kind = "models", runId = "run") =>
  create(SessionEventSchema, { seq, kind, runId });
function fixture(reply: { refreshing?: boolean; status?: string }) {
  const listeners = new Set<(event: SessionEvent) => void>();
  const models = vi.fn(async () => create(SessionModelsReplySchema, reply));
  const received = vi.fn();
  const settled = vi.fn();
  const run = refreshModels(
    { models } as unknown as Parameters<typeof refreshModels>[0],
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    { ref, runId: "run", knownSeq: 5n },
    received,
  );
  run.then(settled, settled);
  const emit = (e: SessionEvent) => listeners.forEach((f) => f(e));
  return { run, models, received, settled, emit, listeners };
}

it("settles when this run's newer catalog arrives, not with the reply", async () => {
  const f = fixture({ refreshing: true });
  expect(f.models).toHaveBeenCalledWith(
    expect.objectContaining({ ref, refresh: true, runId: "run" }),
    expect.anything(),
  );
  await vi.waitFor(() => expect(f.received).toHaveBeenCalledOnce());
  f.emit(event(5n));
  f.emit(event(6n, "models", "other-run"));
  f.emit(event(7n, "assistant"));
  await Promise.resolve();
  expect(f.settled).not.toHaveBeenCalled();
  f.emit(event(8n));
  await f.run;
  expect(f.listeners.size).toBe(0);
});

it("accepts an answer that arrives before the reply", async () => {
  const f = fixture({ refreshing: true });
  f.emit(event(6n));
  await f.run;
});

it("reports why the agent was not asked and keeps what the reply carried", async () => {
  const f = fixture({ status: "reading the catalog requires an idle session" });
  await expect(f.run).rejects.toThrow("requires an idle session");
  expect(f.received).toHaveBeenCalledOnce();
  expect(f.listeners.size).toBe(0);
});

it("reports an agent that cannot answer, or does not", async () => {
  const failed = fixture({ refreshing: true });
  failed.emit(event(6n, "models_status"));
  await expect(failed.run).rejects.toThrow("could not report");
  vi.useFakeTimers();
  const silent = fixture({ refreshing: true });
  const outcome = expect(silent.run).rejects.toThrow("has not answered yet");
  await vi.advanceTimersByTimeAsync(20_000);
  await outcome;
  expect(silent.listeners.size).toBe(0);
});
