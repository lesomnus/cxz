import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  usageProblemMessage,
  UsageReads,
  UsageTimeout,
  type UsageSource,
} from "./usage-reads";

type Client = { read: (signal: AbortSignal) => Promise<number> };
const read = (client: Client, signal: AbortSignal) => client.read(signal);
const answers = (value: number): Client => ({
  read: vi.fn(async () => value),
});
const settled = () => vi.advanceTimersByTimeAsync(0);

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

it("publishes each answer as it comes and gives up on a slow one alone", async () => {
  const reads = new UsageReads<Client, number>(20_000);
  const signals: AbortSignal[] = [];
  const slow: Client = {
    // Ignores its signal, as a stuck transport may.
    read: (signal) => {
      signals.push(signal);
      return new Promise(() => {});
    },
  };
  reads.sync(
    [
      { id: "slow", client: slow },
      { id: "fast", client: answers(1) },
      { id: "gone", problem: "detached" },
      { id: "opening" },
    ],
    "0",
    read,
  );
  expect(reads.snapshot().get("fast")).toEqual({ loading: true });
  await settled();
  expect(Object.fromEntries(reads.snapshot())).toEqual({
    slow: { loading: true },
    fast: { loading: false, data: 1 },
    gone: { loading: false, problem: "detached" },
    opening: { loading: true },
  });
  await vi.advanceTimersByTimeAsync(20_000);
  const { problem, data } = reads.snapshot().get("slow")!;
  expect(problem).toBeInstanceOf(UsageTimeout);
  expect(data).toBeUndefined();
  expect(usageProblemMessage(problem)).toBe("No answer within 20 seconds.");
  expect(signals[0]!.aborted).toBe(true);
  expect(reads.snapshot().get("fast")).toEqual({ loading: false, data: 1 });
});

it("asks nobody again for a list that changed, and all of them for a refresh", async () => {
  const reads = new UsageReads<Client, number>(20_000);
  const dev = answers(1);
  const box = answers(2);
  const sources: UsageSource<Client>[] = [{ id: "dev", client: dev }];
  reads.sync([...sources, { id: "box", problem: "detached" }], "0", read);
  await settled();
  // The detached one attaches.
  reads.sync([...sources, { id: "box", client: box }], "0", read);
  await settled();
  expect(dev.read).toHaveBeenCalledTimes(1);
  expect(reads.snapshot().get("box")).toEqual({ loading: false, data: 2 });

  vi.mocked(dev.read).mockRejectedValue(new Error("no telemetry"));
  reads.sync([...sources, { id: "box", client: box }], "1", read);
  // What was known stays until there is an answer, and not past a refusal.
  expect(reads.snapshot().get("dev")).toEqual({ loading: true, data: 1 });
  await settled();
  expect(reads.snapshot().get("dev")).toEqual({
    loading: false,
    problem: new Error("no telemetry"),
  });
  expect(box.read).toHaveBeenCalledTimes(2);

  reads.sync(sources, "1", read);
  expect([...reads.snapshot().keys()]).toEqual(["dev"]);
});

it("drops the answer to a question that was replaced or left", async () => {
  const reads = new UsageReads<Client, number>(20_000);
  const resolve: ((value: number) => void)[] = [];
  const dev: Client = {
    read: () => new Promise((done) => void resolve.push(done)),
  };
  const changed = vi.fn();
  reads.subscribe(changed);
  reads.sync([{ id: "dev", client: dev }], "0", read);
  reads.sync([{ id: "dev", client: dev }], "1", read);
  resolve[1]!(2);
  await settled();
  resolve[0]!(1);
  await settled();
  expect(reads.snapshot().get("dev")).toEqual({ loading: false, data: 2 });

  reads.sync([{ id: "dev", client: dev }], "2", read);
  changed.mockClear();
  reads.dispose();
  resolve[2]!(3);
  await vi.advanceTimersByTimeAsync(20_000);
  expect(changed).not.toHaveBeenCalled();
});

it("says why a connection has no usage", () => {
  expect(usageProblemMessage("unreachable")).toBe(
    "The hub could not reach this connection's gateway.",
  );
  expect(
    usageProblemMessage(
      new ConnectError(
        "HTTP 503",
        Code.Unavailable,
        new Headers({ "Cxz-Connection-State": "detached" }),
      ),
    ),
  ).toBe("This connection's gateway is not attached to the hub right now.");
  expect(usageProblemMessage(new ConnectError("404", Code.Unimplemented))).toBe(
    "This version of cxz does not report usage. Update it.",
  );
  expect(
    usageProblemMessage(new ConnectError("not yours", Code.PermissionDenied)),
  ).toBe("Refused: not yours");
  expect(
    usageProblemMessage(
      new ConnectError("usage telemetry is unavailable", Code.Unavailable),
    ),
  ).toBe("usage telemetry is unavailable");
});
