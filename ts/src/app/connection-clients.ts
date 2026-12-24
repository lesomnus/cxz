import { useEffect, useRef, useState } from "react";
import type { Account } from "#gen/cxz/account_pb";
import { listAccounts } from "#src/features/accounts/account-data.ts";
import {
  ACCOUNT_INFO_TTL,
  ACCOUNT_LIST_KEY,
} from "#src/shared/api/read-cache.ts";
import { Connection } from "#src/shared/api/connection.ts";
import {
  connectionProblemMessage,
  probeOutcome,
  type ConnectionProblem,
} from "#src/shared/api/connection-state.ts";
import type { RoutableConnection } from "#src/shared/api/routable-connections.ts";
import { recordClientError } from "#src/shared/logs/client-logs.ts";
import { DetachedProbes } from "./detached-probes";
import type { ConnectionInventory } from "./workspace-connections";
import { t } from "#src/shared/i18n/i18n.ts";

const REFRESH_MS = 60_000;

type Clients = {
  catalogs: ReadonlyMap<string, ConnectionInventory>;
  pending: ReadonlySet<string>;
  unavailable: ReadonlyMap<string, ConnectionProblem>;
  auth: "checking" | "required" | "ready" | "failed";
};

function initial(entries: readonly RoutableConnection[]): Clients {
  return {
    catalogs: new Map(),
    pending: new Set(entries.map((entry) => entry.handle)),
    unavailable: new Map(),
    auth: "checking",
  };
}

async function status(baseUrl: string, signal: AbortSignal) {
  const response = await fetch(`${baseUrl}/auth/status`, {
    signal: AbortSignal.any([signal, AbortSignal.timeout(10000)]),
    cache: "no-store",
  });
  if (response.headers.get("content-type")?.includes("text/html"))
    throw new Error(t("Cannot reach cxz"));
  return response;
}

export function useConnectionClients(
  entries: readonly RoutableConnection[],
  gateway: RoutableConnection | undefined,
) {
  const [state, setState] = useState(() => initial(entries));
  const [authVersion, setAuthVersion] = useState(0);
  const retryCheck =
    useRef<(handle: string) => Promise<void> | undefined>(undefined);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const clients = new Map<string, Connection>();
    const refreshAccounts = new Map<string, () => void>();
    const subscriptions: (() => void)[] = [];
    const unavailable = new Map<string, ConnectionProblem>();
    const probing = new Set<string>();
    // Counts lost sign-ins. An answer to a question asked before the last one
    // is about a session that no longer exists.
    let losses = 0;
    const detached = new DetachedProbes((handle) => {
      const target = entries.find((entry) => entry.handle === handle);
      if (target) void check(target);
    });
    const resume = () => detached.resume();
    setState(initial(entries));

    function drop() {
      detached.dispose();
      for (const stop of subscriptions.splice(0)) stop();
      for (const client of clients.values()) client.dispose();
      clients.clear();
      refreshAccounts.clear();
      unavailable.clear();
    }

    // Every connection is reached with the one session the browser has with
    // the hub, so losing it takes all of them. Left running, an inventory's
    // next update would put the workspace back over the sign-in form.
    function signedOut() {
      losses++;
      drop();
      setState({ ...initial(entries), auth: "required" });
    }

    function register(target: RoutableConnection, response: Response) {
      const client = new Connection(
        target.baseUrl,
        undefined,
        undefined,
        response.headers.get("payday-identity") ?? undefined,
      );
      const { handle } = target;
      clients.set(handle, client);
      unavailable.delete(handle);
      detached.stop(handle);
      void client.projectBackend.load();
      let accounts: readonly Account[] | undefined;
      const publish = () => {
        const inventory = client.inventory.snapshot();
        client.attention.observe(inventory.sessions);
        const catalog = { handle, connection: client, inventory, accounts };
        setState((state) => {
          if (signal.aborted) return state;
          const pending = new Set(state.pending);
          pending.delete(handle);
          return {
            ...state,
            catalogs: new Map(state.catalogs).set(handle, catalog),
            pending,
            unavailable: new Map(unavailable),
            auth: "ready",
          };
        });
      };
      subscriptions.push(client.inventory.subscribe(publish));
      publish();

      if (entries.length > 1) {
        const update = () => {
          void client.reads
            .read(
              ACCOUNT_LIST_KEY,
              ACCOUNT_INFO_TTL,
              (signal) => listAccounts(client, signal),
              signal,
            )
            .then(updateAccounts, () => {
              if (!accounts) updateAccounts([]);
            });
        };
        const updateAccounts = (next: readonly Account[]) => {
          if (
            signal.aborted ||
            clients.get(handle) !== client ||
            accounts === next
          )
            return;
          accounts = next;
          publish();
        };
        refreshAccounts.set(handle, update);
        update();
      }
    }

    async function check(target: RoutableConnection) {
      if (probing.has(target.handle)) return;
      probing.add(target.handle);
      const asked = losses;
      let problem: ConnectionProblem = "failed";
      try {
        const response = await status(target.baseUrl, signal);
        signal.throwIfAborted();
        if (asked !== losses) return;
        const outcome = probeOutcome(response);
        if (outcome === "signed-out") return signedOut();
        if (outcome === "ready") return register(target, response);
        problem = outcome;
        if (problem === "detached")
          detached.wait(target.handle, response.headers.get("retry-after"));
        throw new Error(connectionProblemMessage(problem));
      } catch (error) {
        if (signal.aborted || asked !== losses) return;
        if (problem !== "detached") detached.stop(target.handle);
        // Being detached is a state the connection is in, not an error.
        if (
          problem !== "detached" &&
          unavailable.get(target.handle) !== problem
        )
          recordClientError(
            error,
            `${connectionProblemMessage(problem)} (${target.handle})`,
          );
        unavailable.set(target.handle, problem);
        setState((state) => {
          const pending = new Set(state.pending);
          pending.delete(target.handle);
          return {
            ...state,
            pending,
            unavailable: new Map(unavailable),
            auth: target === gateway ? "failed" : state.auth,
          };
        });
      } finally {
        probing.delete(target.handle);
      }
    }

    let lastRefresh = Date.now();
    function refresh() {
      if (
        document.visibilityState !== "visible" ||
        Date.now() - lastRefresh < REFRESH_MS
      )
        return;
      lastRefresh = Date.now();
      if (gateway && !clients.has(gateway.handle)) {
        void start();
        return;
      }
      for (const target of entries) {
        const client = clients.get(target.handle);
        if (client) {
          client.inventory.refresh();
          refreshAccounts.get(target.handle)?.();
          void client.projectBackend.load(true);
        } else void check(target);
      }
    }

    async function start() {
      if (gateway) {
        await check(gateway);
        if (signal.aborted || !clients.has(gateway.handle)) return;
      } else {
        setState((state) => ({ ...state, auth: "ready" }));
      }
      for (const target of entries) if (target !== gateway) void check(target);
    }

    retryCheck.current = (handle) => {
      const target = entries.find((entry) => entry.handle === handle);
      return target && !clients.has(handle) ? check(target) : undefined;
    };
    void start();
    const timer = window.setInterval(refresh, REFRESH_MS);
    document.addEventListener("visibilitychange", refresh);
    document.addEventListener("visibilitychange", resume);
    return () => {
      retryCheck.current = undefined;
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
      document.removeEventListener("visibilitychange", resume);
      controller.abort();
      drop();
    };
  }, [entries, gateway, authVersion]);

  return {
    ...state,
    retry: (handle: string) => retryCheck.current?.(handle),
    recheckAuth: () => {
      setState(initial(entries));
      setAuthVersion((version) => version + 1);
    },
  };
}
