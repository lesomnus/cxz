import { t } from "#src/shared/i18n/i18n.ts";
import type { SessionEvent } from "#gen/cxz/session_pb";
// Bound cached records; the transcript mounts only its visible rows.
export const MAX_EVENTS = 8192;
const internalEventKinds = new Set([
  "raw",
  "state",
  "vendor",
  "intent",
  "receipt",
  "approval_resolved",
  "models",
  "models_status",
  "usage",
  "usage_status",
  "background",
  "history_checkpoint",
  "fork_boundary",
  "queued",
]);

// The journal also carries protocol bytes and control/telemetry snapshots.
// Keep them for replay and metadata, but do not allocate transcript rows for them.
export function isTranscriptEvent(e: SessionEvent) {
  return !internalEventKinds.has(e.kind);
}

export function mergeEvents(
  previous: SessionEvent[],
  incoming: SessionEvent[],
  edge: "older" | "newer" = "newer",
) {
  const map = new Map(previous.map((e) => [e.seq, e]));
  for (const e of incoming) map.set(e.seq, e);
  let sorted = [...map.values()].sort((a, b) =>
    a.seq < b.seq ? -1 : a.seq > b.seq ? 1 : 0,
  );
  if (sorted.length > MAX_EVENTS) {
    // Token/protocol traffic can fill whole pages without adding a single row.
    // Prefer readable records and tool approval resolutions when trimming, while
    // retaining both fetched boundaries for pagination and stream replay.
    sorted = sorted.filter(
      (e, index) =>
        index === 0 ||
        index === sorted.length - 1 ||
        isTranscriptEvent(e) ||
        e.kind === "approval_resolved",
    );
  }
  return edge === "older"
    ? sorted.slice(0, MAX_EVENTS)
    : sorted.slice(-MAX_EVENTS);
}
const decodedPayloads = new WeakMap<Uint8Array, Record<string, any>>();
export function payload(e: SessionEvent): Record<string, any> {
  const saved = decodedPayloads.get(e.payload);
  if (saved) return saved;
  let decoded: Record<string, any>;
  try {
    decoded = JSON.parse(new TextDecoder().decode(e.payload)) ?? {};
  } catch {
    decoded = {};
  }
  // Event payload buffers are immutable snapshots. Read-only callers share
  // their decode; replacing a buffer naturally invalidates the weak cache.
  decodedPayloads.set(e.payload, decoded);
  return decoded;
}
export function detail(e: SessionEvent) {
  try {
    return JSON.stringify(payload(e), null, 2);
  } catch {
    return "";
  }
}
export type Question = {
  key: string;
  header?: string;
  text: string;
  multi: boolean;
  other: boolean;
  secret: boolean;
  options: { label: string; description?: string; preview?: string }[];
};
const normalizedQuestions = new WeakMap<Uint8Array, Map<string, Question[]>>();
export function questions(agent: string, e: SessionEvent): Question[] {
  if (
    !(
      (agent === "codex" &&
        ["agentMessage/questions", "item/tool/requestUserInput"].includes(
          e.text,
        )) ||
      (agent === "claude" && e.text === "AskUserQuestion")
    )
  )
    return [];
  const key = `${agent}:${e.text}`;
  const cached = normalizedQuestions.get(e.payload)?.get(key);
  if (cached) return cached;
  const result = parseQuestions(agent, e);
  let entries = normalizedQuestions.get(e.payload);
  if (!entries) normalizedQuestions.set(e.payload, (entries = new Map()));
  entries.set(key, result);
  return result;
}
function parseQuestions(agent: string, e: SessionEvent): Question[] {
  const p = payload(e);
  const async = agent === "codex" && e.text === "agentMessage/questions";
  let wire: unknown;
  if (async) {
    if (
      p.item?.type !== "agentMessage" ||
      p.item?.delivery !== "async" ||
      !p.item?.id
    )
      return [];
    wire = p.item.questions;
  } else if (agent === "claude" && e.text === "AskUserQuestion")
    wire = p.input?.questions;
  else if (agent === "codex" && e.text === "item/tool/requestUserInput")
    wire = p.params?.questions;
  else return [];
  if (!Array.isArray(wire) || !wire.length) return [];
  const seen = new Set<string>();
  const result: Question[] = [];
  for (const [index, q] of wire.entries()) {
    if (!q || typeof q !== "object") return [];
    const key = async ? String(index) : agent === "claude" ? q.question : q.id;
    const text = async ? q.title : q.question;
    if (
      typeof key !== "string" ||
      !key.trim() ||
      typeof text !== "string" ||
      !text.trim() ||
      seen.has(key)
    )
      return [];
    seen.add(key);
    const choices = q.options ?? [];
    if (!Array.isArray(choices)) return [];
    const labels = new Set<string>();
    const options: Question["options"] = [];
    for (const option of choices) {
      const o = async ? { label: option } : option;
      if (
        !o ||
        typeof o.label !== "string" ||
        !o.label.trim() ||
        labels.has(o.label)
      )
        return [];
      labels.add(o.label);
      options.push({
        label: o.label,
        ...(typeof o.description === "string"
          ? { description: o.description }
          : {}),
        ...(typeof o.preview === "string" ? { preview: o.preview } : {}),
      });
    }
    result.push({
      key,
      text,
      ...(typeof q.header === "string" ? { header: q.header } : {}),
      multi: agent === "claude" && !!q.multiSelect,
      other: async || agent === "claude" || !!q.isOther || options.length === 0,
      secret: !!q.isSecret,
      options,
    });
  }
  return result;
}
export function isQuestionEvent(e: SessionEvent) {
  return (
    e.kind === "approval" &&
    [
      "AskUserQuestion",
      "item/tool/requestUserInput",
      "agentMessage/questions",
    ].includes(e.text)
  );
}
export function approvalTitle(e: SessionEvent) {
  const p = payload(e);
  return e.text === "mcpServer/elicitation/request"
    ? `MCP · ${p.params?.serverName ?? t("Unknown server")}`
    : e.text;
}

const approvalKinds: Record<string, () => string> = {
  "item/commandExecution/requestApproval": () => t("Command"),
  "item/fileChange/requestApproval": () => t("Files"),
  "item/permissions/requestApproval": () => t("Permissions"),
};
// Requests can carry whole files. Look at no more of one than can be shown.
const summaryScan = 4096;
const summaryHead = 150;
const summaryTail = 60;

/**
 * One line of text a person can decide on. What would hide part of it is made
 * visible: line breaks, control characters, and marks that reorder text. A cut
 * keeps both ends, since what matters in a command may be its end.
 */
function oneLine(text: string) {
  const clean = (part: string) =>
    part
      .replace(/[^\S\r\n\u2028\u2029]+/g, " ")
      .replace(/ ?[\r\n\u2028\u2029][\r\n\u2028\u2029 ]*/g, " ⏎ ")
      .replace(/[\p{Cc}\p{Cf}]/gu, "\ufffd");
  const trimmed = text.trim();
  const long = trimmed.length > 2 * summaryScan;
  const head = [...clean(long ? trimmed.slice(0, summaryScan) : trimmed)];
  if (!long && head.length <= summaryHead + summaryTail) return head.join("");
  const tail = long ? [...clean(trimmed.slice(-summaryScan))] : head;
  return `${head.slice(0, summaryHead).join("")} … ${tail.slice(-summaryTail).join("")}`;
}

/** What a pending approval asks for: which tool, and what it would do. */
export function approvalSummary(e: SessionEvent) {
  const root = payload(e);
  const data = root.params ?? root;
  const input = data.input ?? data._meta?.tool_params;
  const text = (value: unknown) =>
    typeof value === "string"
      ? value
      : Array.isArray(value) && value.every((v) => typeof v === "string")
        ? value.join(" ")
        : "";
  const first = (from: Record<string, unknown> | undefined, keys: string[]) => {
    for (const key of keys) {
      const value = text(from?.[key]);
      if (value.trim()) return value;
    }
    return "";
  };
  const json = (value: unknown) =>
    value && typeof value === "object" && Object.keys(value).length
      ? JSON.stringify(value)
      : "";
  const elicitation = e.text === "mcpServer/elicitation/request";
  const asked = elicitation
    ? first(data, ["message", "url"])
    : first(data, ["command"]) ||
      // Only the agent's own tools are known to say what they do in one field.
      (e.text.startsWith("mcp__")
        ? ""
        : first(input, [
            "command",
            "file_path",
            "notebook_path",
            "pattern",
            "url",
            "query",
            "path",
          ])) ||
      json(input) ||
      json(data.permissions) ||
      (Array.isArray(data.changes)
        ? data.changes.map((change: any) => text(change?.path)).join(", ")
        : data.changes && typeof data.changes === "object"
          ? Object.keys(data.changes).join(", ")
          : "") ||
      first(data, ["grantRoot", "message", "reason", "description", "url"]) ||
      json(data);
  return {
    title: oneLine(approvalKinds[e.text]?.() ?? approvalTitle(e)),
    text: oneLine(asked),
  };
}

export function pendingAfter(
  pending: SessionEvent[],
  events: SessionEvent[],
  after = 0n,
) {
  let out = pending;
  for (const e of events) {
    if (e.seq <= after) continue;
    if (e.kind === "fork_boundary") out = [];
    if (e.kind === "state") {
      const current = out.filter((p) => p.runId === e.runId);
      if (current.length !== out.length) out = current;
    }
    if (e.kind === "approval" || e.kind === "approval_resolved") {
      out = out.filter(
        (p) => p.runId !== e.runId || p.requestId !== e.requestId,
      );
      if (e.kind === "approval") out = [...out, e];
    }
  }
  return out;
}
