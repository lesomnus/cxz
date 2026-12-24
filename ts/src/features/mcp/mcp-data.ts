import { isFieldSet, type MessageInitShape } from "@bufbuild/protobuf";
import {
  McpEntrySchema,
  McpKind,
  type McpConnection,
  type McpEntry,
  type McpServerPutRequestSchema,
} from "#gen/cxz/mcp_pb";
import type { ProjectActivation } from "#src/features/settings/components/project-activations.tsx";
import { t } from "#src/shared/i18n/i18n.ts";

/** An environment variable or a header as it is edited. */
export type SecretRow = {
  key: number;
  name: string;
  value: string;
  /** The Manager has a value, which it does not tell. Empty keeps it. */
  stored: boolean;
};
export type ServerDraft = {
  id: string;
  name: string;
  kind: McpKind.STDIO | McpKind.HTTP;
  command: string;
  /** One in each line. */
  args: string;
  url: string;
  env: SecretRow[];
  headers: SecretRow[];
  enabled: boolean;
};

let rows = 0;
export const secretRow = (name = "", stored = false): SecretRow => ({
  key: ++rows,
  name,
  value: "",
  stored,
});

export function draftOf(entry?: McpEntry): ServerDraft {
  const server = entry?.server;
  return {
    id: entry?.id ?? "",
    name: server?.name ?? "",
    kind: server?.kind === McpKind.HTTP ? McpKind.HTTP : McpKind.STDIO,
    command: server?.command ?? "",
    args: server?.args.join("\n") ?? "",
    url: server?.url ?? "",
    env: (entry?.envKeys ?? []).map((name) => secretRow(name, true)),
    headers: (entry?.headerKeys ?? []).map((name) => secretRow(name, true)),
    enabled: server?.enabled ?? false,
  };
}

const secretsOf = ({ kind, env, headers }: ServerDraft) =>
  kind === McpKind.HTTP ? headers : env;

/** What the form can tell is wrong before the Manager is asked. */
export function problemOf(draft: ServerDraft, taken: (id: string) => boolean) {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(draft.id))
    return t(
      "The ID takes up to 64 letters, digits, hyphens and underscores, and begins with a letter or a digit.",
    );
  if (taken(draft.id))
    return t("{id} is registered already.", { id: draft.id });
  const names = secretsOf(draft).map(({ name }) => name);
  if (names.some((name) => !name)) return t("A value has no name.");
  const twice = names.find((name, at) => names.indexOf(name) !== at);
  return twice && t("{name} is there twice.", { name: twice });
}

/**
 * Replaces the definition whole. A value that is stored and was not entered
 * again is named instead, so that it stays; one whose row is gone is dropped.
 */
export function putRequest(
  draft: ServerDraft,
  entry?: McpEntry,
): MessageInitShape<typeof McpServerPutRequestSchema> {
  const rows = secretsOf(draft);
  const given = Object.fromEntries(
    rows
      .filter(({ stored, value }) => !stored || value)
      .map(({ name, value }) => [name, value]),
  );
  const keep = rows
    .filter(({ stored, value }) => stored && !value)
    .map(({ name }) => name);
  const common = {
    name: draft.name.trim() || draft.id,
    kind: draft.kind,
    enabled: draft.enabled,
  };
  if (draft.kind === McpKind.HTTP)
    return {
      id: draft.id,
      server: { ...common, url: draft.url.trim(), headers: given },
      keepHeaders: keep,
    };
  // An argument with a line break in it survives as long as none is edited.
  const args =
    entry?.server && draft.args === entry.server.args.join("\n")
      ? entry.server.args
      : draft.args.split(/\r?\n/).filter(Boolean);
  return {
    id: draft.id,
    server: { ...common, command: draft.command.trim(), args, env: given },
    keepEnv: keep,
  };
}

export const kindName = (kind?: McpKind) =>
  kind === McpKind.HTTP
    ? "HTTP"
    : kind === McpKind.STDIO
      ? "stdio"
      : t("built in");

/** What it is and where it goes. A list never has values of secrets. */
export function detailOf({ id, server }: McpEntry) {
  const target =
    server?.kind === McpKind.HTTP
      ? server.url
      : [server?.command, ...(server?.args ?? [])].filter(Boolean).join(" ");
  return [id, kindName(server?.kind), target].filter(Boolean).join(" · ");
}

export const projectServers = (
  entries: readonly McpEntry[],
): ProjectActivation[] =>
  entries.map((entry) => ({
    id: entry.id,
    name: entry.server?.name || entry.id,
    detail: detailOf(entry),
    inherited: !!entry.server?.enabled,
    decision: isFieldSet(entry, McpEntrySchema.field.override)
      ? entry.override
      : undefined,
  }));

/**
 * What a session's next agent start changes. With neither, a definition is what
 * changed, since the servers are the same.
 */
export function waitingFor(
  connection: McpConnection,
  entries: readonly McpEntry[],
) {
  const next = new Set(
    entries.filter(({ effective }) => effective).map(({ id }) => id),
  );
  return {
    adds: [...next].filter((id) => !(id in connection.servers)).sort(),
    drops: Object.keys(connection.servers)
      .filter((id) => !next.has(id))
      .sort(),
  };
}

/** The agent holds an HTTP connection itself, so cxz has no log or reconnect. */
export const agentHolds = (state: string) => state === "agent-managed HTTP";

export function stateName(state: string) {
  switch (state) {
    case "connected":
      return t("Connected");
    case "connecting":
      return t("Connecting…");
    case "disconnected":
      return t("Disconnected");
    case "not connected":
      return t("Not connected");
    case "failed":
      return t("Failed");
    default:
      return agentHolds(state) ? t("Held by the agent") : state;
  }
}
