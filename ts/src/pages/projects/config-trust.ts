import { ConnectError } from "@connectrpc/connect";
import { errorInfos } from "#src/shared/api/error-info.ts";

// Mirrors internal/configtrust: the manager refuses a configuration that asks
// for something dangerous until a person has said yes to it, and says so with
// this detail. The message lists where each finding is and what it asks for --
// never the values -- between a fixed first and last line.
const prefix = "devcontainer configuration requires explicit trust:";
const suffix = "inspect these settings and explicitly pass --trust-config";

// What kind of access a finding is about. "unknown" is what cxz could not
// judge, and also a class that a newer manager has.
export const findingClasses = [
  "path",
  "command",
  "engine",
  "privilege",
  "namespace",
  "data",
  "unknown",
] as const;
export type FindingClass = (typeof findingClasses)[number];

// kind is absent when the manager is too old to say.
export type TrustFinding = { text: string; kind?: FindingClass };

// The findings a person is being asked to accept, or undefined when the error
// is anything else. Only the structured detail asks; prose that happens to
// mention trust is just an error.
export function trustFindings(error: unknown): TrustFinding[] | undefined {
  const info = errorInfos(error).find(
    (v) => v.domain === "cxz.config" && v.reason === "TRUST_REQUIRED",
  );
  if (!info) return;
  const lines = (error as ConnectError).rawMessage.split("\n");
  const start = lines.findIndex((line) => line.endsWith(prefix));
  const end = lines.findIndex((line) => line.startsWith(suffix));
  const found = lines
    .slice(start + 1, end < 0 ? undefined : end)
    .map((line) => line.trim())
    .filter(Boolean);
  // One for each line, in their order. Anything else says nothing about them.
  const classes = info.metadata["classes"]?.split(",") ?? [];
  if (classes.length !== found.length) return found.map((text) => ({ text }));
  return found.map((text, i) => ({
    text,
    kind: findingClasses.find((v) => v === classes[i]) ?? "unknown",
  }));
}

export function trustRequired(error: unknown): string[] | undefined {
  return trustFindings(error)?.map((v) => v.text);
}
