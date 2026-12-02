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
  matchesResource,
} from "#src/shared/navigation/resource-route.ts";
import {
  defaultConnection,
  resolveConnection,
} from "#src/shared/api/routable-connections.ts";
import { useConnectionClients } from "./connection-clients";
import { WorkspaceInventoriesProvider } from "./workspace-connections";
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
  const explicit =
    route.connection && resolveConnection(entries, route.connection);
  const handle = route.project ?? route.tasks.project ?? route.memoryProject;
  const candidates =
    !route.connection && (route.session || handle)
      ? inventories.filter(({ inventory }) =>
          route.session
            ? inventory.sessions.some((session) =>
                matchesResource(session, route.session),
              )
            : inventory.projects.some((project) =>
                matchesResource(project, handle!),
              ),
        )
      : [];
  const pending =
    access.auth === "ready" &&
    !route.connection &&
    !!(route.session || handle) &&
    entries.length > 1 &&
    (access.pending.size > 0 ||
      inventories.some(({ inventory }) =>
        route.session ? inventory.loading.sessions : inventory.loading.projects,
      ));
  const inferred = candidates.length === 1 ? candidates[0]?.handle : undefined;
  const target =
    explicit ||
    (inferred && resolveConnection(entries, inferred)) ||
    (last.current &&
      access.catalogs.has(last.current) &&
      resolveConnection(entries, last.current)) ||
    (preferred && !access.unavailable.has(preferred.handle)
      ? preferred
      : undefined) ||
    entries.find((entry) => access.catalogs.has(entry.handle)) ||
    preferred;
  const connection = target && access.catalogs.get(target.handle)?.connection;
  if (connection && (explicit || inferred)) last.current = target.handle;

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
  if (route.connection && !explicit) return <NotFoundPage />;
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
  if (candidates.length > 1) {
    return (
      <main className="empty route-not-found">
        <h1>{t("Connection")}</h1>
        {candidates.map(({ handle }) => (
          <RouteLink
            key={handle}
            to="."
            search={(previous) => ({ ...previous, connection: handle })}
          >
            {handle}
          </RouteLink>
        ))}
        <RouteLink to="/session">{t("Back to sessions")}</RouteLink>
      </main>
    );
  }
  if (!connection || !target)
    return (
      <main className="empty route-not-found">
        <h1>{t("Cannot reach cxz")}</h1>
        <small>{target?.handle}</small>
        <RouteLink to="/session" search={{}}>
          {t("Back to sessions")}
        </RouteLink>
        <RouteLink to="/log">{t("Logs")}</RouteLink>
      </main>
    );
  return (
    <WorkspaceInventoriesProvider value={inventories}>
      <ConnectionScope value={target.handle}>
        <Provider app={connection}>
          <Workspace connection={connection} logout={logout}>
            <Fragment key={connection.baseUrl}>{children}</Fragment>
          </Workspace>
        </Provider>
      </ConnectionScope>
    </WorkspaceInventoriesProvider>
  );
}
