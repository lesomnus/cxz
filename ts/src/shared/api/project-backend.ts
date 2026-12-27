import { useEffect, useSyncExternalStore } from "react";
import type { Client } from "@connectrpc/connect";
import { t } from "#src/shared/i18n/i18n.ts";
import type { InstallationService } from "#gen/cxz/installation_pb";
import type { Connection } from "./connection";

type Backend =
  | { status: "idle" | "loading" }
  | { status: "ready"; kind: string }
  | { status: "error"; error: string };

const idle: Backend = { status: "idle" };
const idleSnapshot = (): Backend => idle;
const subscribeIdle = () => () => {};

// One read per authenticated connection. An open picker never owns the request.
export class ProjectBackend {
  private state: Backend = idle;
  private listeners = new Set<() => void>();
  private lifetime = new AbortController();

  constructor(
    private installation: Pick<Client<typeof InstallationService>, "version">,
  ) {}

  snapshot = () => this.state;
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  private publish(state: Backend) {
    if (this.lifetime.signal.aborted) return;
    this.state = state;
    for (const listener of this.listeners) listener();
  }

  async load(retry = false) {
    const { signal } = this.lifetime;
    const { status } = this.state;
    if (signal.aborted || (status !== "idle" && !(retry && status === "error")))
      return;
    this.publish({ status: "loading" });
    try {
      const { projectBackend } = await this.installation.version(
        {},
        { signal, timeoutMs: 10000 },
      );
      if (!projectBackend)
        throw new Error(
          t("The installation did not report a project runtime."),
        );
      this.publish({ status: "ready", kind: projectBackend });
    } catch (error) {
      this.publish({
        status: "error",
        error: error instanceof Error ? error.message : String(error),
      });
    }
  }

  dispose() {
    this.lifetime.abort();
    this.listeners.clear();
  }
}

export function useProjectBackend(connection: Connection | undefined) {
  const backend = connection?.projectBackend;
  useEffect(() => {
    void backend?.load();
  }, [backend]);
  return useSyncExternalStore(
    backend?.subscribe ?? subscribeIdle,
    backend?.snapshot ?? idleSnapshot,
  );
}
