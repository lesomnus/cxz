import { useCallback } from "react";
import type { HubNodes } from "#src/shared/api/hub.ts";
import { useHubPoll } from "./use-hub-poll";

const IDLE_MS = 5_000;
const WAITING_MS = 2_000;

/** The nodes, asked for more often while somebody waits for a machine to join. */
export function useHubNodes(
  api: HubNodes,
  all: boolean,
  waiting: boolean,
  failed: (error: unknown) => void,
) {
  const ask = useCallback(
    (signal: AbortSignal) => api.list(all, signal),
    [api, all],
  );
  const {
    value: nodes,
    error,
    reload,
  } = useHubPoll(ask, waiting ? WAITING_MS : IDLE_MS, failed);
  return { nodes, error, reload };
}
