import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it, vi } from "vitest";
import { SessionEventSchema, SessionSchema } from "#gen/cxz/session_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { accountQuota, readAccountQuota } from "./account-quota";
import {
  Code,
  ConnectError,
  createClient,
  createRouterTransport,
} from "@connectrpc/connect";
import { SessionService } from "#gen/cxz/session_svc_pb";
import { diagnosticTransport } from "#src/shared/logs/rpc-diagnostics.ts";
import { ClientErrors } from "#src/shared/errors/client-errors.ts";

it("keeps repeated optional quota reads out of alerts while retaining missing-session diagnostics", async () => {
  const errors = new ClientErrors();
  const sessions = createClient(
    SessionService,
    diagnosticTransport(
      createRouterTransport((router) =>
        router.service(SessionService, {
          transcript: () => {
            throw new ConnectError(
              "session not found: missing-runtime",
              Code.Unknown,
            );
          },
        }),
      ),
      "https://quota.invalid",
      { errors, write: () => {}, notify: () => true },
    ),
  );
  await expect(
    sessions.transcript({
      ref: { key: { case: "runtimeId", value: "missing-runtime" } },
      limit: 1,
    }),
  ).rejects.toThrow("session not found");
  expect(errors.snapshot()[0].notify).toBe(true);
  for (let attempt = 0; attempt < 2; attempt++) {
    await expect(
      readAccountQuota(
        { sessions },
        "codex",
        [create(SessionSchema, { runtimeId: "missing-runtime" })],
        new AbortController().signal,
      ),
    ).rejects.toThrow("session not found");
  }
  expect(errors.snapshot()).toHaveLength(1);
  expect(errors.snapshot()[0]).toMatchObject({
    status: "active",
    notify: false,
    count: 3,
    code: "Unknown",
  });
});

const event = (timeMs: number, seq: bigint, text: string, payload: unknown) =>
  create(SessionEventSchema, {
    timeMs: BigInt(timeMs),
    seq,
    kind: "usage",
    text,
    payload: new TextEncoder().encode(JSON.stringify(payload)),
  });
const codex = (usedPercent: number) => ({
  rateLimits: {
    primary: { usedPercent, windowDurationMins: 300 },
    secondary: { usedPercent: 40, windowDurationMins: 10080 },
  },
});

it("orders account snapshots by time across independent session sequences and selects the constraining window", () => {
  const events = [
    event(2000, 1n, "account/rateLimits/updated", codex(20)),
    event(1000, 900n, "account/rateLimits/updated", codex(95)),
  ];
  const quota = accountQuota("codex", events);
  expect(quota?.remaining).toBe(60);
  expect(quota?.period).toBe("weekly");
  expect(events[0].timeMs).toBe(2000n);
});

it("retains numeric Claude windows across failed probes and partial notifications without inventing reset usage", () => {
  const events = [
    event(1000, 1n, "get_usage", {
      rate_limits: {
        five_hour: { utilization: 80, resets_at: 10 },
        seven_day: { utilization: 40, resets_at: 20 },
      },
    }),
    event(2000, 2n, "rate_limit_event", {
      rate_limit_info: {
        rateLimitType: "seven_day",
        utilization: 0.75,
        resetsAt: 20,
      },
    }),
    event(3000, 3n, "get_usage", {
      rate_limits_available: false,
      rate_limits: null,
    }),
  ];
  expect(accountQuota("claude", events, 5000)?.remaining).toBe(20);
  expect(accountQuota("claude", events, 10000)?.remaining).toBe(25);
  expect(accountQuota("claude", events, 20000)).toBeUndefined();
  expect(
    accountQuota("codex", [event(1000, 1n, "turn_end", { totalTokens: 500 })]),
  ).toBeUndefined();
});

it("bounds metadata reads, tolerates one inaccessible session and deduplicates session identities", async () => {
  let active = 0;
  let peak = 0;
  const transcript = vi.fn(
    async (request: { ref: { key: { value: string } }; limit: number }) => {
      peak = Math.max(peak, ++active);
      await new Promise((resolve) => setTimeout(resolve, 1));
      active--;
      if (request.ref.key.value === "inaccessible") throw new Error("Offline");
      return {
        metadata: [event(1000, 1n, "account/rateLimits/updated", codex(90))],
      };
    },
  );
  const sessions = [
    "inaccessible",
    "one",
    "two",
    "three",
    "four",
    "five",
    "one",
    "",
  ].map((runtimeId) => create(SessionSchema, { runtimeId }));
  const c = { sessions: { transcript } } as unknown as Pick<
    Connection,
    "sessions"
  >;
  const quota = await readAccountQuota(
    c,
    "codex",
    sessions,
    new AbortController().signal,
  );
  expect(quota?.remaining).toBe(10);
  expect(peak).toBe(4);
  expect(transcript).toHaveBeenCalledTimes(6);
  expect(transcript.mock.calls.every(([request]) => request.limit === 1)).toBe(
    true,
  );
  const controller = new AbortController();
  controller.abort();
  await expect(
    readAccountQuota(c, "codex", sessions, controller.signal),
  ).rejects.toThrow();
  expect(transcript).toHaveBeenCalledTimes(6);
});

describe("a session switched to another account", () => {
  const switched = (runtimeId: string) =>
    create(SessionSchema, {
      runtimeId,
      dateAccountBound: timestampFromMs(5000),
    });
  const read = (
    sessions: Parameters<typeof readAccountQuota>[2],
    metadata: Record<string, ReturnType<typeof event>[]>,
  ) =>
    readAccountQuota(
      {
        sessions: {
          transcript: async (request: { ref: { key: { value: string } } }) => ({
            metadata: metadata[request.ref.key.value],
          }),
        },
      } as unknown as Pick<Connection, "sessions">,
      "codex",
      sessions,
      new AbortController().signal,
    );
  const usage = (timeMs: number, usedPercent: number, runId = "first") => {
    const e = event(
      timeMs,
      BigInt(timeMs),
      "account/rateLimits/updated",
      codex(usedPercent),
    );
    e.runId = runId;
    return e;
  };

  it("leaves the quota unknown while only the old account was measured", async () => {
    expect(
      await read([switched("moved")], { moved: [usage(4999, 90)] }),
    ).toBeUndefined();
  });

  it("shows what was measured since the switch", async () => {
    const quota = await read([switched("moved")], {
      moved: [usage(4999, 90), usage(5000, 55, "second")],
    });
    expect(quota?.remaining).toBe(45);
  });

  it("keeps an earlier run's value when the account did not change", async () => {
    const restarted = create(SessionSchema, {
      runtimeId: "restarted",
      status: { runId: "second" },
    });
    const metadata = { restarted: [usage(4000, 90)] };
    expect((await read([restarted], metadata))?.remaining).toBe(10);
    // Nor when it was restarted after a switch and a measurement.
    const moved = switched("moved");
    moved.status = restarted.status;
    expect((await read([moved], { moved: [usage(6000, 80)] }))?.remaining).toBe(
      20,
    );
  });

  it("uses the account's other session", async () => {
    const other = create(SessionSchema, { runtimeId: "other" });
    const quota = await read([switched("moved"), other], {
      moved: [usage(4999, 90)],
      other: [usage(1000, 70)],
    });
    expect(quota?.remaining).toBe(30);
  });
});
