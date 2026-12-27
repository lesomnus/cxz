import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { AccountSchema } from "#gen/cxz/account_pb";
import {
  ConversationStatsReplySchema,
  ConversationStatsValuesSchema,
} from "#gen/cxz/session_svc_pb";
import type { RoutableConnection } from "#src/shared/api/routable-connections.ts";
import {
  accountNodes,
  type ConnectionAccountUsage,
  mergeAccountUsage,
  mergeInstallations,
  sortAccountUsage,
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
  const made = `hub-${"0f".repeat(16)}`;
  const away = new Error("away");
  const usage = (
    alias: string,
    inputTokens: bigint | Error,
    more: {
      profileKey?: string;
      agent?: string;
      authBackend?: string;
      loginIdentity?: string;
    } = {},
  ) => ({
    account: create(AccountSchema, {
      alias,
      agent: "claude",
      profileKey: alias,
      ...more,
    }),
    ...(inputTokens instanceof Error
      ? { problem: inputTokens }
      : { values: create(ConversationStatsValuesSchema, { inputTokens }) }),
  });
  const node = (
    connection: string,
    accounts: ReturnType<typeof usage>[] | Error | undefined,
    { kept, omitted = 0 }: { kept?: string[]; omitted?: number } = {},
  ): ConnectionAccountUsage => ({
    connection,
    kept: kept && new Set(kept),
    ...(accounts instanceof Error
      ? { problem: accounts }
      : accounts && { answer: { accounts, omitted } }),
  });
  /** A row in one line, as in internal/accountusage/merge_test.go. */
  const told = (...connections: ConnectionAccountUsage[]) =>
    mergeAccountUsage(connections).map((row) =>
      [
        `${row.account.alias}@${row.counted.join("+")}=${row.values?.inputTokens ?? "?"}`,
        ...row.missing.map(({ connection }) => `-${connection}`),
        ...row.waiting.map((connection) => `~${connection}`),
        `${row.counted.length}/${accountNodes(row)}`,
        ...(row.kept ? [] : ["own"]),
      ].join(" "),
    );

  it("adds an account made at the hub, whatever it is called", () => {
    expect(
      told(
        node("dev", [usage("work", 3n, { profileKey: made })]),
        node("box", [usage("office", 4n, { profileKey: made })]),
      ),
    ).toEqual(["work@dev+box=7 2/2"]);
  });

  it("adds a Claude account that logs in differently on two nodes", () => {
    const at = (tokens: bigint, authBackend: string) => [
      usage("work", tokens, { profileKey: made, authBackend }),
    ];
    expect(
      told(
        node("dev", at(3n, "brokered-access-token")),
        node("box", at(4n, "project-local-oauth")),
      ),
    ).toEqual(["work@dev+box=7 2/2"]);
  });

  it("does not take one name on two nodes for one account", () => {
    expect(
      told(node("dev", [usage("work", 3n)]), node("box", [usage("work", 4n)])),
    ).toEqual(["work@dev=3 1/1 own", "work@box=4 1/1 own"]);
  });

  it("adds what the hub took over from a node where the hub says it keeps it", () => {
    expect(
      told(
        node("dev", [usage("work", 3n)], { kept: ["work"] }),
        node("box", [usage("work", 4n)], { kept: ["work"] }),
        node("k8s", [usage("work", 5n)], { kept: [] }),
      ),
    ).toEqual(["work@dev+box=7 2/2", "work@k8s=5 1/1 own"]);
  });

  it("does not take one account of two agents for one", () => {
    const at = (agent: string) => [
      usage("work", 1n, { profileKey: made, agent }),
    ];
    expect(told(node("dev", at("claude")), node("box", at("codex")))).toEqual([
      "work@dev=1 1/1",
      "work@box=1 1/1",
    ]);
  });

  it("keeps logins pinned to different provider accounts apart", () => {
    const at = (tokens: bigint, loginIdentity?: string) => [
      usage("work", tokens, { profileKey: made, loginIdentity }),
    ];
    expect(
      told(
        node("a", at(1n, "alice")),
        node("b", at(2n, "bob")),
        node("c", at(4n, "alice")),
        node("d", at(8n)),
      ),
    ).toEqual(["work@a+c=5 2/2", "work@b=2 1/1", "work@d=8 1/1"]);
    // A login that is not pinned disputes nothing.
    expect(told(node("a", at(1n, "alice")), node("b", at(2n)))).toEqual([
      "work@a+b=3 2/2",
    ]);
  });

  it("is incomplete without a node that may have the account", () => {
    const work = (tokens: bigint | Error) =>
      usage("work", tokens, { profileKey: made });
    expect(
      told(
        node("dev", [work(3n), usage("mine", 1n)], { kept: [made] }),
        node("off", away, { kept: [made] }),
        node("without", away, { kept: [] }),
        node("unknown", away),
        node("failed", [work(away)], { kept: [made] }),
        node("many", [], { kept: [made], omitted: 2 }),
        node("slow", undefined, { kept: [made] }),
      ),
    ).toEqual([
      "work@dev=3 -failed -off -unknown -many ~slow 1/6",
      "mine@dev=1 1/1 own",
    ]);
  });

  it("is unknown and not zero when nothing answered", () => {
    expect(told(node("box", [usage("work", away)]))).toEqual([
      "work@=? -box 0/1 own",
    ]);
  });
});

describe("sortAccountUsage", () => {
  const rows = (
    [
      ["b", 5n, 0.2],
      ["c", undefined],
      ["a", 5n, undefined],
      ["d", 9n, 0.1],
    ] as const
  ).map(([alias, inputTokens, cost]) => ({
    account: create(AccountSchema, { alias }),
    kept: false,
    counted: inputTokens === undefined ? [] : ["dev"],
    missing: [],
    waiting: [],
    values:
      inputTokens === undefined
        ? undefined
        : create(ConversationStatsValuesSchema, {
            inputTokens,
            reportedCostUsd: cost ?? 0,
            costReportedTurns: cost ? 1n : 0n,
          }),
  }));
  it.each([
    ["account", false, "abcd"],
    ["account", true, "dcba"],
    ["inputTokens", true, "dabc"],
    ["inputTokens", false, "abdc"],
    // One that reported no cost did not cost nothing.
    ["reportedCostUsd", false, "dbac"],
    ["reportedCostUsd", true, "bdac"],
    ["nodes", false, "cabd"],
  ] as const)("by %s, descending %s", (by, descending, want) => {
    expect(
      sortAccountUsage(rows, { by, descending })
        .map(({ account }) => account.alias)
        .join(""),
    ).toBe(want);
  });
});
