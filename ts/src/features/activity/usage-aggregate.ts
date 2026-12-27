import { create } from "@bufbuild/protobuf";
import {
  ConversationStatsReplySchema,
  ConversationStatsValuesSchema,
  type ConversationStatsReply,
  type ConversationStatsValues,
} from "#gen/cxz/session_svc_pb";
import type { Account } from "#gen/cxz/account_pb";
import type { ConnectionProblem } from "#src/shared/api/connection-state.ts";
import type { RoutableConnection } from "#src/shared/api/routable-connections.ts";

/** One installation, however many rows of the connection list lead to it. */
export type UsageInstallation<C> = {
  id: string;
  aliases: string[];
  handles: string[];
  /** Absent while it is not open. */
  client?: C;
  /** Why it is not open. Absent with no client: not known yet. */
  problem?: ConnectionProblem;
};

/**
 * What there is to ask. Two rows with one id in the list are one installation
 * before anything answered; `mergeInstallations` finds the others.
 */
export function usageInstallations<C>(
  entries: readonly RoutableConnection[],
  clients: ReadonlyMap<string, C>,
  unavailable: ReadonlyMap<string, ConnectionProblem>,
): UsageInstallation<C>[] {
  const rows = new Map<string, RoutableConnection[]>();
  for (const entry of entries) {
    const id = entry.id ?? entry.handle;
    rows.set(id, [...(rows.get(id) ?? []), entry]);
  }
  return [...rows].map(([id, same]) => {
    const handles = same.map(({ handle }) => handle);
    const open = handles.find((handle) => clients.has(handle));
    const known = handles.every((handle) => unavailable.has(handle));
    return {
      id,
      aliases: same.map(({ alias }) => alias),
      handles,
      client: open === undefined ? undefined : clients.get(open),
      problem:
        open === undefined && known ? unavailable.get(handles[0]!) : undefined,
    };
  });
}

export type InstallationAnswer = {
  /** What the installation calls itself; empty from one that has no such id. */
  installation?: string;
  state: "answered" | "waiting" | "failed";
};

/**
 * The installations behind what was asked: those that gave the same id are one,
 * under all its names and by the one that answered. Without an id a connection
 * is an installation of its own.
 */
export function mergeInstallations<C>(
  sources: readonly UsageInstallation<C>[],
  answerOf: (id: string) => InstallationAnswer,
): UsageInstallation<C>[] {
  const groups = new Map<string, UsageInstallation<C>[]>();
  for (const source of sources) {
    const { installation } = answerOf(source.id);
    const group = installation
      ? `installation/${installation}`
      : `connection/${source.id}`;
    groups.set(group, [...(groups.get(group) ?? []), source]);
  }
  return [...groups.values()].map((same) => {
    if (same.length === 1) return same[0]!;
    const by = (state: InstallationAnswer["state"]) =>
      same.find(({ id }) => answerOf(id).state === state);
    return {
      ...(by("answered") ?? by("waiting") ?? same[0]!),
      aliases: same.flatMap(({ aliases }) => aliases),
      handles: same.flatMap(({ handles }) => handles),
    };
  });
}

/**
 * The counted connections that may be another counted one. A connection whose
 * id is unknown may be any of them. One of an installation without an id can
 * only be another such: the same installation would have given the other its id.
 */
export function undistinguished<T extends { installation?: string }>(
  counted: readonly T[],
): T[] {
  const without = counted.filter(({ installation }) => !installation);
  const unknown = without.some(
    ({ installation }) => installation === undefined,
  );
  return without.length > 1 || (unknown && counted.length > 1) ? without : [];
}

const counters = [
  "events",
  "inputMessages",
  "assistantEvents",
  "conversationBytes",
  "eventContentBytes",
  "finishedTurns",
  "inputTokens",
  "outputTokens",
  "cacheReadTokens",
  "cacheWriteTokens",
  "tokenReportedTurns",
  "costReportedTurns",
] as const;

export function sumUsageValues(
  values: readonly (ConversationStatsValues | undefined)[],
): ConversationStatsValues {
  const sum = create(ConversationStatsValuesSchema);
  for (const value of values) {
    if (!value) continue;
    for (const name of counters) sum[name] += value[name];
    sum.reportedCostUsd += value.reportedCostUsd;
  }
  // Adding dollars in binary leaves digits nobody reported.
  sum.reportedCostUsd = Number(sum.reportedCostUsd.toFixed(9));
  return sum;
}

/** The sum of what answered; nothing at all when nothing did. */
export function sumUsage(
  replies: readonly ConversationStatsReply[],
): ConversationStatsReply | undefined {
  if (!replies.length) return;
  const days = new Map<string, (ConversationStatsValues | undefined)[]>();
  for (const reply of replies)
    for (const { date, values } of reply.days)
      days.set(date, [...(days.get(date) ?? []), values]);
  const least = (a: bigint, b: bigint) => (a < b ? a : b);
  const most = (a: bigint, b: bigint) => (a > b ? a : b);
  return create(ConversationStatsReplySchema, {
    fromMs: replies.map(({ fromMs }) => fromMs).reduce(least),
    toMs: replies.map(({ toMs }) => toMs).reduce(most),
    generatedMs: replies.map(({ generatedMs }) => generatedMs).reduce(least),
    total: sumUsageValues(replies.map(({ total }) => total)),
    days: [...days]
      .sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([date, values]) => ({ date, values: sumUsageValues(values) })),
  });
}

type AccountIdentity = Pick<
  Account,
  | "id"
  | "alias"
  | "name"
  | "agent"
  | "authBackend"
  | "loginIdentity"
  | "profileKey"
>;
export type AccountUsage = {
  account: AccountIdentity;
  values?: ConversationStatsValues;
  problem?: unknown;
};
/** What one installation said of its accounts. */
export type InstallationAccounts = {
  accounts: readonly AccountUsage[];
  /** How many it has besides those it listed. */
  omitted: number;
};
export type ConnectionAccountUsage = {
  connection: string;
  /** Absent while it is not known, and for good with a problem. */
  answer?: InstallationAccounts;
  problem?: unknown;
  /** The accounts there that the hub keeps, by profile key, if that is known. */
  kept?: ReadonlySet<string>;
};
export type AccountUsageRow = {
  account: AccountIdentity;
  /** Kept at the hub, and so one on several nodes. Any other is one node's own. */
  kept: boolean;
  /** The connections that are in `values`. */
  counted: string[];
  /** Absent when none of its connections answered for it. */
  values?: ConversationStatsValues;
  /** The connections that have it, or may, and are not in `values`. */
  missing: { connection: string; problem: unknown }[];
  /** Those that may yet answer. */
  waiting: string[];
};

/** An installation has more accounts than it lists. */
export class AccountsOmitted extends Error {
  constructor(readonly count: number) {
    super(`${count} more accounts are not listed.`);
  }
}

/**
 * A key that a hub made. It is random, so nodes have it in common only from
 * there. An account that was a node's first keeps that node's key, which is its
 * alias: two nodes may have that by chance, and only the hub tells them apart.
 */
const madeAtHub = /^hub-[0-9a-f]{32}$/;

/**
 * One row for each account, by the same rules as internal/accountusage. Only an
 * account that the hub keeps is one over several nodes, and is known by its id.
 * Even then two logins pinned to different provider accounts are two, and a
 * login that is not pinned goes with neither.
 */
export function mergeAccountUsage(
  connections: readonly ConnectionAccountUsage[],
): AccountUsageRow[] {
  type Entry = AccountUsage & { connection: string; same?: string };
  const entries = connections.flatMap(({ connection, answer, kept }) =>
    (answer?.accounts ?? []).map((usage): Entry => {
      const { id, profileKey, agent, authBackend } = usage.account;
      const same =
        madeAtHub.test(profileKey) || kept?.has(profileKey)
          ? JSON.stringify([
              id.length ? [...id] : profileKey,
              agent,
              // Each installation chooses how a Claude account logs in.
              agent === "claude" ? "" : authBackend,
            ])
          : undefined;
      return { ...usage, connection, same };
    }),
  );
  const pins = new Map<string, Set<string>>();
  for (const { same, account } of entries) {
    if (!same || !account.loginIdentity) continue;
    pins.set(same, (pins.get(same) ?? new Set()).add(account.loginIdentity));
  }
  const rows = new Map<unknown, Entry[]>();
  for (const entry of entries) {
    const { same } = entry;
    const pin = entry.account.loginIdentity;
    const disputed = !!same && (pins.get(same)?.size ?? 0) > 1;
    const row =
      !same || (disputed && !pin)
        ? entry
        : disputed
          ? JSON.stringify([same, pin])
          : same;
    rows.set(row, [...(rows.get(row) ?? []), entry]);
  }
  return [...rows.values()].map((found) => {
    const { account, same } = found[0]!;
    const answered = found.filter(({ values }) => values);
    const listed = new Set(found.map(({ connection }) => connection));
    const missing = found
      .filter(({ values }) => !values)
      .map(({ connection, problem }) => ({ connection, problem }));
    const waiting: string[] = [];
    if (same)
      for (const { connection, answer, problem, kept } of connections) {
        if (kept && !kept.has(account.profileKey)) continue;
        if (listed.has(connection)) continue;
        if (!answer && problem === undefined) waiting.push(connection);
        else if (!answer) missing.push({ connection, problem });
        else if (answer.omitted)
          missing.push({
            connection,
            problem: new AccountsOmitted(answer.omitted),
          });
      }
    return {
      account,
      kept: !!same,
      counted: answered.map(({ connection }) => connection),
      values: answered.length
        ? sumUsageValues(answered.map(({ values }) => values))
        : undefined,
      missing,
      waiting,
    };
  });
}

/** How many nodes an account's usage should be of. */
export const accountNodes = ({ counted, missing, waiting }: AccountUsageRow) =>
  counted.length + missing.length + waiting.length;

export type AccountUsageColumn =
  | "account"
  | "nodes"
  | "inputTokens"
  | "outputTokens"
  | "cacheReadTokens"
  | "cacheWriteTokens"
  | "finishedTurns"
  | "reportedCostUsd";
export type AccountUsageSort = {
  by: AccountUsageColumn;
  descending: boolean;
};

/** An account whose number is not known comes last, whichever way it is sorted. */
export function sortAccountUsage(
  rows: readonly AccountUsageRow[],
  { by, descending }: AccountUsageSort,
): AccountUsageRow[] {
  const name = ({ account }: AccountUsageRow) => account.name || account.alias;
  const of = (row: AccountUsageRow) => {
    if (by === "nodes") return row.counted.length;
    if (by === "account" || !row.values) return undefined;
    if (by === "reportedCostUsd" && !row.values.costReportedTurns)
      return undefined;
    return row.values[by];
  };
  const byName = (a: AccountUsageRow, b: AccountUsageRow) =>
    name(a).localeCompare(name(b));
  const way = descending ? -1 : 1;
  return [...rows].sort((a, b) => {
    if (by === "account") return way * byName(a, b);
    const [x, y] = [of(a), of(b)];
    if (x === undefined || y === undefined)
      return Number(x === undefined) - Number(y === undefined) || byName(a, b);
    return x < y ? -way : x > y ? way : byName(a, b);
  });
}
