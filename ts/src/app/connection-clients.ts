import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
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
import {
  isHub,
  reconcileConnections,
  type RoutableConnection,
} from "#src/shared/api/routable-connections.ts";
import { hubUser, type HubUser } from "#src/shared/api/hub.ts";
import {
  onRefusal,
  RefusalChecks,
  refusedConnection,
} from "#src/shared/api/refusals.ts";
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
  /** Signing in is asked for because a session ended while the page was open. */
  ended: boolean;
  /** A connection that was open here and that the hub no longer lists. */
  removed?: RoutableConnection;
  /** Who is signed in, on a hub of several people. */
  user?: HubUser;
};

function initial(entries: readonly RoutableConnection[]): Clients {
  return {
    catalogs: new Map(),
    pending: new Set(entries.map((entry) => entry.handle)),
    unavailable: new Map(),
    auth: "checking",
    ended: false,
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
  /** Where the browser signs in, which may be a hub and no connection itself. */
  gateway: RoutableConnection | undefined,
  refreshConnections: () => Promise<void>,
) {
  const [state, setState] = useState(() => initial(entries));
  const [authVersion, setAuthVersion] = useState(0);
  const retryCheck =
    useRef<(handle: string) => Promise<void> | undefined>(undefined);
  const reconcile =
    useRef<(next: readonly RoutableConnection[]) => void>(undefined);
  const askSession = useRef<() => void>(undefined);
  const latest = useRef({ entries, gateway, refreshConnections });
  latest.current = { entries, gateway, refreshConnections };
  // A list asked for again comes as new objects. Only another place to sign in
  // starts everything over.
  const authority =
    gateway &&
    JSON.stringify([
      gateway.handle,
      gateway.id,
      gateway.baseUrl,
      gateway.entry?.transport,
    ]);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let current = latest.current.entries;
    const { gateway } = latest.current;
    let established = !gateway;
    let wasSignedOut = false;
    const clients = new Map<string, Connection>();
    const refreshAccounts = new Map<string, () => void>();
    const subscriptions = new Map<string, () => void>();
    const unavailable = new Map<string, ConnectionProblem>();
    const probing = new Set<RoutableConnection>();
    // Counts lost sign-ins. An answer to a question asked before the last one
    // is about a session that no longer exists.
    let losses = 0;
    const checks = new RefusalChecks();
    // Connections the hub refused as such. One of these that leaves the list
    // was taken away, rather than replaced by another list.
    const refused = new Set<string>();
    const detached = new DetachedProbes((handle) => {
      const target = current.find((entry) => entry.handle === handle);
      if (target) void check(target);
    });
    const resume = () => detached.resume();
    setState(initial(current));

    function release(handle: string) {
      detached.stop(handle);
      subscriptions.get(handle)?.();
      subscriptions.delete(handle);
      clients.get(handle)?.dispose();
      clients.delete(handle);
      refreshAccounts.delete(handle);
      unavailable.delete(handle);
    }
    function drop() {
      for (const { handle } of current) release(handle);
    }

    // Every connection is reached with the one session the browser has with
    // the hub, so losing it takes all of them. Left running, an inventory's
    // next update would put the workspace back over the sign-in form.
    function signedOut() {
      losses++;
      const ended = established;
      established = false;
      wasSignedOut = true;
      drop();
      setState((state) => ({
        ...initial(current),
        auth: "required",
        ended: ended || state.ended,
      }));
    }

    // A call or a subscription was refused for want of a session. The same
    // question the page starts with settles whether it is gone.
    function confirmSession() {
      const target = gateway ?? current[0];
      if (!target || !established) return;
      const asked = losses;
      void checks.run("session", async () => {
        const response = await status(target.baseUrl, signal);
        if (signal.aborted || asked !== losses) return false;
        const outcome = probeOutcome(response);
        if (outcome === "signed-out") signedOut();
        return outcome === "ready";
      });
    }

    // The hub refused a connection it listed before: it is asked for the list
    // again, and [reconcile] sees whether the connection is still on it.
    function confirmListed({ handle }: RoutableConnection) {
      refused.add(handle);
      void checks.run(handle, async () => {
        await latest.current.refreshConnections();
        return true;
      });
    }
    const stopRefusals = onRefusal(({ status, url }) => {
      if (status === 401) return confirmSession();
      const target = refusedConnection(current, url);
      if (target) confirmListed(target);
    });
    askSession.current = confirmSession;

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
      subscriptions.set(handle, client.inventory.subscribe(publish));
      publish();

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
      if (current.length > 1) update();
    }

    const relevant = (target: RoutableConnection) =>
      target === gateway || current.includes(target);

    async function check(target: RoutableConnection) {
      if (probing.has(target)) return;
      probing.add(target);
      const asked = losses;
      let problem: ConnectionProblem = "failed";
      try {
        const response = await status(target.baseUrl, signal);
        signal.throwIfAborted();
        if (asked !== losses || !relevant(target)) return;
        const outcome = probeOutcome(response);
        if (outcome === "signed-out") return signedOut();
        if (
          (response.status === 403 || response.status === 404) &&
          target.handle !== gateway?.handle
        )
          confirmListed(target);
        if (outcome === "ready") {
          refused.delete(target.handle);
          if (target.handle === gateway?.handle) {
            const user = await hubUser(response);
            signal.throwIfAborted();
            if (asked !== losses) return;
            established = true;
            setState((state) => ({
              ...state,
              user,
              auth: isHub(gateway) ? "ready" : state.auth,
            }));
            // Somebody signed in elsewhere in this browser. The list is from
            // before, and nobody's.
            if (wasSignedOut)
              void latest.current.refreshConnections().catch(() => {});
            wasSignedOut = false;
            if (isHub(gateway)) return;
          }
          return register(target, response);
        }
        problem = outcome;
        if (problem === "detached")
          detached.wait(target.handle, response.headers.get("retry-after"));
        throw new Error(connectionProblemMessage(problem));
      } catch (error) {
        if (signal.aborted || asked !== losses || !relevant(target)) return;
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
            auth: target.handle === gateway?.handle ? "failed" : state.auth,
          };
        });
      } finally {
        probing.delete(target);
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
      if (gateway && !established) {
        void start();
        return;
      }
      for (const target of current) {
        const client = clients.get(target.handle);
        if (client) {
          client.inventory.refresh();
          if (current.length > 1) refreshAccounts.get(target.handle)?.();
          void client.projectBackend.load(true);
        } else void check(target);
      }
    }

    async function start() {
      if (gateway) {
        await check(gateway);
        if (signal.aborted || !established) return;
      } else {
        setState((state) => ({ ...state, auth: "ready" }));
      }
      for (const target of current)
        if (target.handle !== gateway?.handle) void check(target);
    }

    reconcile.current = (next) => {
      const { connections, added, removed } = reconcileConnections(
        current,
        next,
      );
      current = connections;
      if (!added.length && !removed.length) return;
      for (const { handle } of removed) release(handle);
      const gone = removed.find(
        ({ handle, id }) =>
          refused.has(handle) &&
          !current.some((entry) =>
            id ? entry.id === id : entry.handle === handle,
          ),
      );
      for (const { handle } of removed) refused.delete(handle);
      setState((state) => {
        const catalogs = new Map(state.catalogs);
        const pending = new Set(state.pending);
        for (const { handle } of removed) {
          catalogs.delete(handle);
          pending.delete(handle);
        }
        for (const { handle } of added) pending.add(handle);
        return {
          ...state,
          catalogs,
          pending,
          unavailable: new Map(unavailable),
          removed: gone ?? state.removed,
        };
      });
      // Which connection an account is on is a question only among several.
      if (current.length > 1)
        for (const update of refreshAccounts.values()) update();
      if (established) for (const target of added) void check(target);
    };

    retryCheck.current = (handle) => {
      const target = current.find((entry) => entry.handle === handle);
      return target && !clients.has(handle) ? check(target) : undefined;
    };
    void start();
    const timer = window.setInterval(refresh, REFRESH_MS);
    document.addEventListener("visibilitychange", refresh);
    document.addEventListener("visibilitychange", resume);
    return () => {
      retryCheck.current = undefined;
      reconcile.current = undefined;
      askSession.current = undefined;
      stopRefusals();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
      document.removeEventListener("visibilitychange", resume);
      controller.abort();
      drop();
    };
  }, [authority, authVersion]);
  // Before the paint, so a connection that just joined is never seen as one
  // that failed.
  useLayoutEffect(() => reconcile.current?.(entries), [entries]);
  const recheckAuth = useCallback(() => {
    setState(initial(latest.current.entries));
    setAuthVersion((version) => version + 1);
  }, []);

  const confirmSession = useCallback(() => askSession.current?.(), []);
  const forgetRemoved = useCallback(
    () => setState((state) => ({ ...state, removed: undefined })),
    [],
  );

  return {
    ...state,
    confirmSession,
    forgetRemoved,
    retry: (handle: string) => retryCheck.current?.(handle),
    recheckAuth,
  };
}
