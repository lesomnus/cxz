import { useEffect, useRef, useState } from "react";
import type { HubNode, HubNodes } from "#src/shared/api/hub.ts";

const IDLE_MS = 5_000;
const WAITING_MS = 2_000;

/**
 * The hub does not say when a node changes, so it is asked while somebody is
 * looking, and more often while they wait for a machine to join.
 */
export function useHubNodes(
  api: HubNodes,
  all: boolean,
  waiting: boolean,
  failed: (error: unknown) => void,
) {
  const [nodes, setNodes] = useState<readonly HubNode[]>();
  const [error, setError] = useState("");
  const [asked, setAsked] = useState(0);
  const onFailure = useRef(failed);
  onFailure.current = failed;
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let busy = false;
    async function ask() {
      clearTimeout(timer);
      if (busy || document.visibilityState !== "visible") return;
      busy = true;
      try {
        const next = await api.list(all, signal);
        if (signal.aborted) return;
        setNodes(next);
        setError("");
      } catch (error) {
        if (signal.aborted) return;
        setError(error instanceof Error ? error.message : String(error));
        onFailure.current(error);
      } finally {
        busy = false;
        if (!signal.aborted)
          timer = setTimeout(ask, waiting ? WAITING_MS : IDLE_MS);
      }
    }
    void ask();
    document.addEventListener("visibilitychange", ask);
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", ask);
    };
  }, [api, all, waiting, asked]);
  return { nodes, error, reload: () => setAsked((n) => n + 1) };
}
