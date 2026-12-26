import type { SettingsDocument } from "./editor-settings";

export const modelAgents = ["claude", "codex"] as const;
export const defaultModelKey = (agent: string) =>
  `session.defaultModel.${agent}`;

/** What the manager accepts as a model ID or alias; see settings.ValidateModel. */
export function isModelName(value: unknown): value is string {
  return (
    typeof value === "string" &&
    !!value &&
    !value.startsWith("-") &&
    !/[\s\p{Cc}]/u.test(value) &&
    new TextEncoder().encode(value).length <= 200
  );
}

/**
 * The model this browser starts an agent's sessions with in place of the
 * installation's default: empty is the provider's own, undefined is no
 * preference.
 */
export function browserSessionModel(document: SettingsDocument, agent: string) {
  const key = defaultModelKey(agent);
  const value = Object.hasOwn(document, key) ? document[key] : undefined;
  return value === "" || isModelName(value) ? value : undefined;
}

/** What a new session starts with, and whose choice that is. */
export function startingModel(
  document: SettingsDocument,
  agent: string,
  installation: string,
) {
  const own = browserSessionModel(document, agent);
  return own === undefined
    ? { model: installation, from: "installation" as const }
    : { model: own, from: "browser" as const };
}
