import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  type FormEvent,
  type PropsWithChildren,
  Fragment,
  useMemo,
  useRef,
  useState,
} from "react";
import { useRouterState } from "@tanstack/react-router";
import { Provider } from "@lesomnus/payday/react";
import { authenticate } from "#src/shared/api/connection.ts";
import { Button } from "@lesomnus/nox";
import { Workspace } from "./workspace-shell";
import "#src/app/styles/style.css";
import { useRouteConnections, useWorkspaceRoute } from "./router";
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
import { ConnectionProblemPage } from "./connection-problem-page";
import { useConnectionClients } from "./connection-clients";
import {
  WorkspaceConnectionAccess,
  WorkspaceInventoriesProvider,
} from "./workspace-connections";
import { NotFoundPage } from "#src/pages/not-found/not-found-page.tsx";

export function App({ children }: PropsWithChildren) {
  const route = useWorkspaceRoute();
  const entries = useRouteConnections();
  useLocale();
  const preferred = defaultConnection(entries);
  const gateway = entries.find((entry) => entry.entry?.transport !== "gateway");
  const access = useConnectionClients(entries, gateway);
  const inventories = useMemo(
    () =>
      entries.flatMap(({ handle }) => {
        const catalog = access.catalogs.get(handle);
        return catalog ? [catalog] : [];
      }),
    [entries, access.catalogs],
  );
  const last = useRef<string>(undefined);
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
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
  if (connection && !pending) last.current = target.handle;

  const authOrigin = gateway?.baseUrl ?? location.origin;

  async function login(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await authenticate(token, authOrigin);
      setToken("");
      setError("");
      access.recheckAuth();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }

  async function logout() {
    const r = await fetch(`${authOrigin}/auth/logout`, { method: "POST" });
    if (!r.ok) throw Error(t("Sign out failed"));
    for (const { connection: client } of inventories) {
      client.drafts.clear();
      client.attention.clear();
      client.selection.clear();
      await client.forgetCachedTasks();
    }
    access.recheckAuth();
  }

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
  if (route.conn && !explicit) return <NotFoundPage />;
  if (access.auth === "required")
    return (
      <main className="login">
        <h1>cxz</h1>
        <p>{t("Your projects, wherever you are.")}</p>
        <form onSubmit={login}>
          <label>
            {t("Web access token")}
            <input
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              autoComplete="current-password"
              required
            />
          </label>
          <Button disabled={busy}>{t("Connect")}</Button>
        </form>
        <p role="alert">{error}</p>
        <small>{gateway?.handle}</small>
        <RouteLink to="/log">{t("Logs")}</RouteLink>
      </main>
    );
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
  if (!connection || !target)
    return (
      <ConnectionProblemPage
        key={target?.handle}
        handle={target?.handle}
        problem={(target && access.unavailable.get(target.handle)) ?? "failed"}
        retry={async () => {
          if (target) await access.retry(target.handle);
        }}
      />
    );
  return (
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
  );
}
