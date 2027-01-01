import { create } from "@bufbuild/protobuf";
import type { Session } from "#gen/cxz/session_pb";
import { SessionRefSchema } from "#gen/cxz/session_svc_pb";
import { ref, type Connection } from "#src/shared/api/connection.ts";
import {
  centralLoginMessage,
  requiredCentralLogin,
} from "#src/features/accounts/login-required.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import {
  manageSession,
  resumableStates,
  type SessionOperation,
} from "./session-actions";

export type SessionControlKind = SessionOperation | "erase";
export type SessionControlConnection = Pick<
  Connection,
  "sessions" | "store" | "drafts" | "attention" | "conversations"
>;
export type SessionTarget = {
  id: Uint8Array;
  runtimeId: string;
  name: string;
  run: string;
  creation: string;
};
export function controlTarget(s: Session): SessionTarget {
  return {
    id: s.id.slice(),
    runtimeId: s.runtimeId,
    name: s.name || s.alias || s.runtimeId,
    run: s.status?.runId ?? "",
    creation: s.clientId,
  };
}
export function canControl(s: Session, kind: SessionControlKind) {
  if (kind === "erase") return true;
  if (!s.status) return false;
  const stopped = resumableStates.has(s.status.state);
  if (kind === "resume") return stopped;
  return !!s.status.runId && (kind === "restart" || !stopped);
}

async function assertTarget(
  c: SessionControlConnection,
  target: SessionTarget,
) {
  const current = await c.sessions.get(
    { ref: ref(target.runtimeId), select: { all: true } },
    { timeoutMs: 20_000 },
  );
  if (
    (current.status?.runId ?? "") !== target.run ||
    (target.creation && current.clientId !== target.creation) ||
    current.id.length !== target.id.length ||
    current.id.some((value, i) => value !== target.id[i])
  )
    throw new Error(t("Session run changed. Open the menu again."));
}

export async function performSessionControl(
  c: SessionControlConnection,
  target: SessionTarget,
  kind: SessionControlKind,
) {
  if (kind === "erase") {
    await assertTarget(c, target);
    await c.sessions.erase(
      { key: { case: "id", value: target.id } },
      { timeoutMs: 120_000 },
    );
    c.store.apply("cxz.Session", [{ key: target.id }]);
    c.drafts.delete(target.runtimeId);
    c.attention.reset(target.runtimeId);
    c.conversations.delete(target.runtimeId);
    return;
  }
  const updated = await manageSession(
    c.sessions,
    create(SessionRefSchema, ref(target.runtimeId)),
    kind,
    target.run,
  );
  c.store.apply("cxz.Session", [{ key: updated.id, value: updated }]);
}

export type SessionBatchResult<T> = { target: SessionTarget } & (
  | { ok: true; value: T }
  | { ok: false; error: string }
);

// Bound runtime startup/deletion pressure, keep per-session outcomes, and never
// retry commands automatically after a transport failure.
export async function settleSessions<T>(
  targets: readonly SessionTarget[],
  run: (target: SessionTarget) => Promise<T>,
  settled?: () => void,
) {
  const results: SessionBatchResult<T>[] = new Array(targets.length);
  let next = 0;
  async function worker() {
    while (next < targets.length) {
      const index = next++,
        target = targets[index]!;
      try {
        results[index] = { target, ok: true, value: await run(target) };
      } catch (error) {
        const account = requiredCentralLogin(error);
        results[index] = {
          target,
          ok: false,
          error: account ? centralLoginMessage(account) : String(error),
        };
      }
      settled?.();
    }
  }
  await Promise.all(
    Array.from({ length: Math.min(3, targets.length) }, worker),
  );
  return results;
}
