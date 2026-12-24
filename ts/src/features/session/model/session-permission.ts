import type { Client } from "@connectrpc/connect";
import type { SessionEvent } from "#gen/cxz/session_pb";
import type { SessionRef, SessionService } from "#gen/cxz/session_svc_pb";
import { t } from "#src/shared/i18n/i18n.ts";

export type PermissionMode = "ask" | "full";

/**
 * The journal is what says which policy is in force. The catalog's session
 * status is not saved again for a policy change, so it can stay behind until
 * the next state change.
 */
export function isPermissionMode(event: Pick<SessionEvent, "kind" | "text">) {
  return (
    event.kind === "permission" &&
    (event.text === "ask" || event.text === "full")
  );
}

export function permissionModeLabel(mode: string) {
  if (mode === "ask") return t("Ask");
  if (mode === "full") return t("Full control");
}

/** The states in which the session supervisor accepts a policy change. */
export function canChangePermission(runId: string, state: string) {
  return !!runId && ["idle", "working", "waiting_input"].includes(state);
}

/**
 * Resolves once the supervisor has saved the policy. The saved policy itself
 * arrives as a journal event, for this client as for every other one, so a
 * request that fails or whose answer is lost leaves nothing to take back.
 */
export async function changePermission(
  client: Pick<Client<typeof SessionService>, "permission">,
  ref: SessionRef,
  runId: string,
  mode: PermissionMode,
) {
  const receipt = await client.permission(
    { ref, runId, clientId: crypto.randomUUID(), mode },
    { timeoutMs: 10_000 },
  );
  if (receipt.status !== "accepted")
    throw new Error(t("The permission mode change was not confirmed."));
}
