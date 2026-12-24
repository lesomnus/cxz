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

/** This browser's starting model for an agent; empty is the provider's default. */
export function defaultSessionModel(document: SettingsDocument, agent: string) {
  const key = defaultModelKey(agent);
  const value = Object.hasOwn(document, key) ? document[key] : "";
  return isModelName(value) ? value : "";
}
