import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  type PropsWithChildren,
  Fragment,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useRouterState } from "@tanstack/react-router";
import { Provider } from "@lesomnus/payday/react";
import { Workspace } from "./workspace-shell";
import "#src/app/styles/style.css";
import {
  useRefreshConnections,
  useRouteConnections,
  useRouteHub,
  useWorkspaceRoute,
} from "./router";
import { SignIn } from "./sign-in";
import { HubNodesPage } from "./hub-nodes-page";
import { LogsPage } from "#src/pages/logs/logs-page.tsx";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";
import {
  ConnectionScope,
  resourceLocation,
  findResourceConnection,
  type RouteResource,
} from "#src/shared/navigation/resource-route.ts";
import {
  defaultConnection,
  resolveConnection,
} from "#src/shared/api/routable-connections.ts";
import {
  ConnectionProblemPage,
  RemovedConnectionPage,
} from "./connection-problem-page";
import { useConnectionClients } from "./connection-clients";
import {
  HubSession,
  WorkspaceConnectionAccess,
  WorkspaceInventoriesProvider,
} from "./workspace-connections";
import { NotFoundPage } from "#src/pages/not-found/not-found-page.tsx";

export function App({ children }: PropsWithChildren) {
  const route = useWorkspaceRoute();
  const entries = useRouteConnections();
  useLocale();
  const preferred = defaultConnection(entries);
  const hub = useRouteHub();
  const refreshConnections = useRefreshConnections();
  // Where the browser signs in: the hub, or the installation serving this page.
  const gateway =
    hub ?? entries.find((entry) => entry.entry?.transport !== "gateway");
  const access = useConnectionClients(entries, gateway, refreshConnections);
  const inventories = useMemo(
    () =>
      entries.flatMap(({ handle }) => {
        const catalog = access.catalogs.get(handle);
        return catalog ? [catalog] : [];
      }),
    [entries, access.catalogs],
  );
  const last = useRef<string>(undefined);
  const [nodesHeld, setNodesHeld] = useState(false);
  const page = useRouterState({ select: (state) => state.location.href });
  const hint = useRouterState({
    select: (state) => state.location.state.cxzConnection,
  });
  const explicit = route.conn && resolveConnection(entries, route.conn);
  const hinted =
    hint && access.catalogs.has(hint) && resolveConnection(entries, hint);
  const project = route.project ?? route.tasks.project ?? route.memoryProject;
  const kind: RouteResource = route.session
    ? "sessions"
    : route.account
      ? "accounts"
      : "projects";
  const handle = route.session || route.account || project;
  const match =
    !route.conn && handle && findResourceConnection(inventories, kind, handle);
  const inferred = match ? resolveConnection(entries, match.handle) : undefined;
  const pending =
    access.auth === "ready" &&
    !route.conn &&
    !hinted &&
    !!handle &&
    entries.length > 1 &&
    entries
      .slice(0, inferred ? entries.indexOf(inferred) : entries.length)
      .some(({ handle }) => {
        if (access.pending.has(handle)) return true;
        const catalog = access.catalogs.get(handle);
        return (
          catalog &&
          (kind === "accounts"
            ? catalog.accounts === undefined
            : catalog.inventory.loading[kind])
        );
      });
  const target =
    explicit ||
    hinted ||
    inferred ||
    (last.current &&
      access.catalogs.has(last.current) &&
      resolveConnection(entries, last.current)) ||
    (preferred && !access.unavailable.has(preferred.handle)
      ? preferred
      : undefined) ||
    entries.find((entry) => access.catalogs.has(entry.handle)) ||
    preferred;
  const connection = target && access.catalogs.get(target.handle)?.connection;
  // One that just left the list is still what was open here, until the clients
  // have followed the list and said whether it was taken away.
  const leaving =
    !!last.current &&
    access.catalogs.has(last.current) &&
    !resolveConnection(entries, last.current);
  if (connection && !pending && !leaving && !access.removed)
    last.current = target.handle;

  const authOrigin = gateway?.baseUrl ?? location.origin;

  async function logout() {
    const r = await fetch(`${authOrigin}/auth/logout`, { method: "POST" });
    if (!r.ok) throw Error(t("Sign out failed"));
    for (const { connection: client } of inventories) {
      client.drafts.clear();
      client.attention.clear();
      client.selection.clear();
      await client.forgetCachedTasks();
    }
    await refreshConnections().catch(() => {});
    access.recheckAuth();
  }

  // The node that was open, taken away meanwhile. Whoever is among their nodes
  // already sees that it is not there.
  const { removed, forgetRemoved } = access;
  const amongNodes = route.settingsTopic === "connections" && !route.conn;
  const gone =
    removed &&
    !amongNodes &&
    (route.conn
      ? !!resolveConnection([removed], route.conn)
      : last.current === removed.handle)
      ? removed
      : undefined;
  useEffect(() => {
    if (removed && !gone) forgetRemoved();
  }, [removed, gone, forgetRemoved]);

  const { user, confirmSession } = access;
  const session = useMemo(
    () => user && { user, refreshConnections, signedOut: confirmSession },
    [user, refreshConnections, confirmSession],
  );

  if (!connection && route.resource === "logs")
    return (
      <div
        style={{ height: "100dvh", display: "flex", flexDirection: "column" }}
      >
        <RouteLink {...resourceLocation("sessions")}>
          {t("Back to sessions")}
        </RouteLink>
        <LogsPage />
      </div>
    );
  if (gone && access.auth === "ready")
    return <RemovedConnectionPage name={gone.alias} left={forgetRemoved} />;
  // Until somebody signed in, a hub's list is not theirs and says nothing about
  // the connection an address names.
  if (route.conn && !explicit && !(hub && access.auth !== "ready"))
    return <NotFoundPage />;
  if (access.auth === "required")
    return (
      <SignIn
        origin={authOrigin}
        hub={!!hub}
        ended={access.ended}
        handle={gateway?.handle}
        page={page}
        signedIn={async () => {
          await refreshConnections();
          access.recheckAuth();
        }}
      />
    );
  const nodesPage = session && (
    <HubSession value={session}>
      <HubNodesPage
        user={session.user}
        empty={!entries.length}
        logout={logout}
        hold={setNodesHeld}
      />
    </HubSession>
  );
  if (nodesPage && nodesHeld) return nodesPage;
  if (
    access.auth === "checking" ||
    pending ||
    (access.auth === "ready" && target && access.pending.has(target.handle))
  )
    return (
      <main className="empty route-not-found" role="status">
        {t("Loading…")}
      </main>
    );
  if (
    nodesPage &&
    !connection &&
    (!entries.length || route.settingsTopic === "connections")
  )
    return nodesPage;
  if (!connection || !target)
    return (
      <ConnectionProblemPage
        key={target?.handle}
        handle={target?.handle ?? gateway?.handle}
        problem={(target && access.unavailable.get(target.handle)) ?? "failed"}
        manage={!!user}
        retry={async () => {
          if (target) await access.retry(target.handle);
        }}
      />
    );
  return (
    <HubSession value={session}>
      <WorkspaceInventoriesProvider value={inventories}>
        <WorkspaceConnectionAccess value={access}>
          <ConnectionScope value={target.handle}>
            <Provider app={connection}>
              <Workspace connection={connection} logout={logout}>
                <Fragment key={connection.baseUrl}>{children}</Fragment>
              </Workspace>
            </Provider>
          </ConnectionScope>
        </WorkspaceConnectionAccess>
      </WorkspaceInventoriesProvider>
    </HubSession>
  );
}
