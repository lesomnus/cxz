import { useEffect } from "react";
import { createContextValues } from "@connectrpc/connect";
import { key } from "@lesomnus/payday/store";
import type { Project } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { notifyError } from "#src/shared/errors/error-notification.ts";
import { starting } from "./project-state";

const FOLLOW_MS = 5_000;

/**
 * Reads a project while it is being started. The Manager looks at its projects
 * when one is read and only now and then otherwise, and what it sees reaches
 * every watch, so this is what makes the end of a start show soon.
 */
export function useFollowStart(
  c: Pick<Connection, "projects">,
  projects: readonly Project[],
) {
  const project = projects.find(starting);
  const id = project && key(project.id);
  useEffect(() => {
    if (!project) return;
    const controller = new AbortController();
    const { signal } = controller;
    let busy = false;
    const timer = setInterval(async () => {
      if (busy || document.visibilityState !== "visible") return;
      busy = true;
      try {
        await c.projects.get(
          { ref: { key: { case: "id", value: project.id } } },
          {
            signal,
            timeoutMs: 10_000,
            // The watch reports a lost connection already.
            contextValues: createContextValues().set(notifyError, false),
          },
        );
      } catch {
        /* Asked again at the next turn. */
      } finally {
        busy = false;
      }
    }, FOLLOW_MS);
    return () => {
      clearInterval(timer);
      controller.abort();
    };
  }, [c, id]);
}
