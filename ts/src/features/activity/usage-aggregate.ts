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
export type ConnectionAccountUsage = {
  connection: string;
  accounts: readonly AccountUsage[];
};
export type AccountUsageRow = {
  account: AccountIdentity;
  connections: string[];
  /** Absent when none of its connections answered for it. */
  values?: ConversationStatsValues;
  /** The connections that did not, and are not in `values`. */
  missing: { connection: string; problem: unknown }[];
};

/**
 * One row for each account. A profile key is what says that accounts of two
 * installations are one. A key defaults to the alias, though, so two logins
 * pinned to different provider accounts outweigh it: those are two people's
 * "work". An account whose login is not pinned then goes with neither.
 */
export function mergeAccountUsage(
  connections: readonly ConnectionAccountUsage[],
): AccountUsageRow[] {
  type Entry = AccountUsage & { connection: string };
  const entries = connections.flatMap(({ connection, accounts }) =>
    accounts.map((usage): Entry => ({ ...usage, connection })),
  );
  const keyOf = ({ profileKey, agent, authBackend }: AccountIdentity) =>
    profileKey && JSON.stringify([profileKey, agent, authBackend]);
  const pins = new Map<string, Set<string>>();
  for (const { account } of entries) {
    const key = keyOf(account);
    if (!key || !account.loginIdentity) continue;
    pins.set(key, (pins.get(key) ?? new Set()).add(account.loginIdentity));
  }
  const rows = new Map<unknown, Entry[]>();
  for (const entry of entries) {
    const key = keyOf(entry.account);
    const pin = entry.account.loginIdentity;
    const disputed = (pins.get(key)?.size ?? 0) > 1;
    const row =
      !key || (disputed && !pin)
        ? entry
        : disputed
          ? JSON.stringify([key, pin])
          : key;
    rows.set(row, [...(rows.get(row) ?? []), entry]);
  }
  return [...rows.values()].map((same) => {
    const answered = same.filter(({ values }) => values);
    return {
      account: same[0]!.account,
      connections: same.map(({ connection }) => connection),
      values: answered.length
        ? sumUsageValues(answered.map(({ values }) => values))
        : undefined,
      missing: same
        .filter(({ values }) => !values)
        .map(({ connection, problem }) => ({ connection, problem })),
    };
  });
}
