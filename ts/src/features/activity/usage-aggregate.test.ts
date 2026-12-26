import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { AccountSchema } from "#gen/cxz/account_pb";
import {
  ConversationStatsReplySchema,
  ConversationStatsValuesSchema,
} from "#gen/cxz/session_svc_pb";
import type { RoutableConnection } from "#src/shared/api/routable-connections.ts";
import {
  mergeAccountUsage,
  mergeInstallations,
  sumUsage,
  undistinguished,
  type InstallationAnswer,
  usageInstallations,
} from "./usage-aggregate";

const row = (alias: string, id?: string): RoutableConnection => ({
  alias,
  handle: `@${alias}`,
  id,
  baseUrl: `/c/${id ?? alias}`,
  primary: false,
});

describe("usageInstallations", () => {
  it("counts two rows of one installation once, by whichever is open", () => {
    const client = {};
    const found = usageInstallations(
      [row("dev", "1"), row("box", "2"), row("dev-again", "1")],
      new Map([["@dev-again", client]]),
      new Map([
        ["@dev", "detached" as const],
        ["@box", "unreachable" as const],
      ]),
    );
    expect(found).toHaveLength(2);
    expect(found[0]).toMatchObject({
      id: "1",
      aliases: ["dev", "dev-again"],
      problem: undefined,
    });
    expect(found[0]!.client).toBe(client);
    expect(found[1]).toMatchObject({
      id: "2",
      client: undefined,
      problem: "unreachable",
    });
  });

  it("does not call a connection unavailable while one way to it is untried", () => {
    const [found] = usageInstallations(
      [row("dev", "1"), row("dev-again", "1")],
      new Map(),
      new Map([["@dev", "detached" as const]]),
    );
    expect(found).toMatchObject({ client: undefined, problem: undefined });
  });

  it("keeps rows without an id apart", () => {
    expect(
      usageInstallations([row("a"), row("b")], new Map(), new Map()),
    ).toHaveLength(2);
  });
});

describe("mergeInstallations", () => {
  const merge = (answers: Record<string, InstallationAnswer>) =>
    mergeInstallations(
      usageInstallations(
        Object.keys(answers).map((alias) => row(alias, alias)),
        new Map(),
        new Map(),
      ),
      (id) => answers[id]!,
    ).map(({ id, aliases, handles }) => [id, aliases.join(), handles.join()]);

  it("makes one of the connections that gave one id, by the one that answered", () => {
    expect(
      merge({
        dialed: { installation: "x", state: "failed" },
        other: { installation: "y", state: "answered" },
        slow: { installation: "x", state: "waiting" },
        node: { installation: "x", state: "answered" },
      }),
    ).toEqual([
      ["node", "dialed,slow,node", "@dialed,@slow,@node"],
      ["other", "other", "@other"],
    ]);
    // An answer that may still come is worth more than a refusal.
    expect(
      merge({
        dialed: { installation: "x", state: "failed" },
        node: { installation: "x", state: "waiting" },
      }),
    ).toEqual([["node", "dialed,node", "@dialed,@node"]]);
  });

  it("does not take connections without an id for one", () => {
    expect(
      merge({
        old: { installation: "", state: "answered" },
        older: { installation: "", state: "answered" },
        unread: { state: "failed" },
        unread2: { state: "failed" },
      }),
    ).toHaveLength(4);
  });
});

it("says which counted connections could be the same installation", () => {
  const of = (...ids: (string | undefined)[]) =>
    undistinguished(ids.map((installation) => ({ installation }))).length;
  expect(of("x", "y")).toBe(0);
  // An old manager alone cannot be one that reported an id.
  expect(of("x", "")).toBe(0);
  expect(of("x", "", "")).toBe(2);
  // One that could not be asked may be any other.
  expect(of("x", undefined)).toBe(1);
  expect(of(undefined)).toBe(0);
});

describe("sumUsage", () => {
  const reply = (
    fromMs: bigint,
    toMs: bigint,
    days: Record<string, bigint>,
    cost = 0,
  ) =>
    create(ConversationStatsReplySchema, {
      fromMs,
      toMs,
      total: {
        inputTokens: Object.values(days).reduce((a, b) => a + b, 0n),
        reportedCostUsd: cost,
        costReportedTurns: cost ? 1n : 0n,
      },
      days: Object.entries(days).map(([date, inputTokens]) => ({
        date,
        values: { inputTokens },
      })),
    });

  it("adds totals and merges days by date, in order", () => {
    const sum = sumUsage([
      reply(10n, 90n, { "2026-10-02": 5n, "2026-10-04": 1n }, 0.1),
      reply(20n, 95n, { "2026-10-01": 7n, "2026-10-02": 3n }, 0.2),
    ])!;
    expect(sum.total).toMatchObject({
      inputTokens: 16n,
      reportedCostUsd: 0.3,
      costReportedTurns: 2n,
    });
    expect(
      sum.days.map(({ date, values }) => [date, values?.inputTokens]),
    ).toEqual([
      ["2026-10-01", 7n],
      ["2026-10-02", 8n],
      ["2026-10-04", 1n],
    ]);
    expect([sum.fromMs, sum.toMs]).toEqual([10n, 95n]);
  });

  it("keeps counters beyond a JavaScript integer exact", () => {
    const many = 9007199254740993n;
    expect(
      sumUsage([
        reply(0n, 1n, { "2026-10-01": many }),
        reply(0n, 1n, { "2026-10-01": 1n }),
      ])!.total!.inputTokens,
    ).toBe(many + 1n);
  });

  it("is unknown and not zero when nothing answered", () => {
    expect(sumUsage([])).toBeUndefined();
  });
});

describe("mergeAccountUsage", () => {
  const usage = (
    alias: string,
    inputTokens: bigint | Error,
    more: { profileKey?: string; agent?: string; loginIdentity?: string } = {},
  ) => ({
    account: create(AccountSchema, { alias, agent: "claude", ...more }),
    ...(inputTokens instanceof Error
      ? { problem: inputTokens }
      : { values: create(ConversationStatsValuesSchema, { inputTokens }) }),
  });
  const merge = (...accounts: ReturnType<typeof usage>[][]) =>
    mergeAccountUsage(
      accounts.map((accounts, index) => ({
        connection: ["dev", "box", "k8s"][index]!,
        accounts,
      })),
    ).map(({ account, connections, values }) => [
      account.alias,
      connections.join("+"),
      values?.inputTokens,
    ]);

  it("adds accounts of one profile key, whatever they are called", () => {
    expect(
      merge(
        [usage("work", 3n, { profileKey: "work" })],
        [usage("office", 4n, { profileKey: "work" })],
      ),
    ).toEqual([["work", "dev+box", 7n]]);
  });

  it("lists an account without a key for each connection", () => {
    expect(
      merge(
        [usage("work", 3n, { profileKey: "work" })],
        [usage("work", 4n)],
        [usage("work", 5n)],
      ),
    ).toEqual([
      ["work", "dev", 3n],
      ["work", "box", 4n],
      ["work", "k8s", 5n],
    ]);
  });

  it("does not take one key of two agents for one account", () => {
    expect(
      merge(
        [usage("work", 3n, { profileKey: "work" })],
        [usage("work", 4n, { profileKey: "work", agent: "codex" })],
      ),
    ).toHaveLength(2);
  });

  it("keeps logins pinned to different provider accounts apart", () => {
    const at = (tokens: bigint, loginIdentity?: string) =>
      usage("work", tokens, { profileKey: "work", loginIdentity });
    expect(merge([at(3n, "alice")], [at(4n, "bob")], [at(5n)])).toEqual([
      ["work", "dev", 3n],
      ["work", "box", 4n],
      ["work", "k8s", 5n],
    ]);
    // A login that is not pinned disputes nothing.
    expect(merge([at(3n, "alice")], [at(4n)])).toEqual([
      ["work", "dev+box", 7n],
    ]);
  });

  it("names the connections a merged account is missing", () => {
    const problem = new Error("no telemetry");
    const accounts = (tokens: bigint | Error) => [
      usage("work", tokens, { profileKey: "work" }),
    ];
    const [partial] = mergeAccountUsage([
      { connection: "dev", accounts: accounts(3n) },
      { connection: "box", accounts: accounts(problem) },
    ]);
    expect(partial).toMatchObject({
      connections: ["dev", "box"],
      values: { inputTokens: 3n },
      missing: [{ connection: "box", problem }],
    });
    const [none] = mergeAccountUsage([
      { connection: "box", accounts: accounts(problem) },
    ]);
    expect(none!.values).toBeUndefined();
  });
});
