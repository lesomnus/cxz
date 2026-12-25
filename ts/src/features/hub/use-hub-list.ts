import { useContext, useState } from "react";
import { HubSession } from "#src/app/workspace-connections.ts";
import { HubError } from "#src/shared/api/hub.ts";
import { useHubPoll } from "./use-hub-poll";

const EVERY_MS = 5_000;
/** While something is on its way to a node that is there. */
const MOVING_MS = 1_000;

/**
 * What the hub keeps of one kind for a person, and doing one thing at a time to
 * it. `ask` has to keep its identity; `moving` says whether a change is on its
 * way to a node.
 */
export function useHubList<T>(
  ask: (signal: AbortSignal) => Promise<T>,
  moving: (list: T) => boolean,
) {
  const session = useContext(HubSession);
  const [soon, setSoon] = useState(false);
  const failed = (error: unknown) => {
    if (error instanceof HubError && error.status === 401) session?.signedOut();
  };
  const {
    value: list,
    error,
    reload,
  } = useHubPoll(ask, soon ? MOVING_MS : EVERY_MS, failed);
  const isMoving = list !== undefined && moving(list);
  if (isMoving !== soon) setSoon(isMoving);

  const [busy, setBusy] = useState("");
  const [actionError, setActionError] = useState("");
  const act = async (key: string, run: () => Promise<void>) => {
    if (busy) return;
    setBusy(key);
    setActionError("");
    try {
      await run();
    } catch (error) {
      setActionError(errorText(error));
      failed(error);
    } finally {
      setBusy("");
      reload();
    }
  };
  return { list, error, reload, failed, busy, act, actionError };
}

export function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}
