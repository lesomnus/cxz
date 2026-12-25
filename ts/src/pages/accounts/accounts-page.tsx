import { useContext } from "react";
import { SegmentedControl } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import type { Session } from "#gen/cxz/session_pb";
import type { Project } from "#gen/cxz/project_pb";
import { AccountsView } from "#src/features/accounts/accounts-view.tsx";
import { AllConnectionsUsage } from "#src/features/activity/all-connections-usage.tsx";
import { useRouteConnections, useWorkspaceRoute } from "#src/app/router.tsx";
import { useNavigate } from "@tanstack/react-router";
import {
  ConnectionScope,
  useResourceRoutes,
} from "#src/shared/navigation/resource-route.ts";
import {
  ResourcePage,
  ResourceToolbar,
} from "#src/shared/components/resource-layout.tsx";
import pageStyles from "#src/shared/components/resource-page.module.css";
import resourceStyles from "#src/shared/components/resource-surface.module.css";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
export function AccountsPage({
  c,
  sessions,
  projects = [],
  sessionsLoading,
}: {
  c: Connection;
  sessions: Session[];
  projects?: Project[];
  sessionsLoading?: boolean;
}) {
  useLocale();
  const { accountLocation } = useResourceRoutes();
  const navigate = useNavigate();
  const { account, accountScope } = useWorkspaceRoute();
  const connections = useRouteConnections();
  const current = useContext(ConnectionScope).replace(/^@/, "");
  const all = accountScope === "all";
  // With one connection there is nothing to choose, unless an address did.
  const scope = (connections.length > 1 || all) && (
    <SegmentedControl
      label={t("Scope")}
      size="compact"
      value={all ? "all" : "connection"}
      options={[
        { value: "connection", label: current },
        { value: "all", label: t("All connections") },
      ]}
      onChange={(value) => {
        const location = accountLocation();
        void navigate(
          value === "all"
            ? {
                to: "/account",
                search: { ...location.search, scope: "all" },
                state: location.state,
              }
            : location,
        );
      }}
    />
  );
  if (all)
    return (
      <ResourcePage aria-label={t("Usage of all connections")}>
        <ResourceToolbar aria-label={t("Usage toolbar")}>
          {scope}
        </ResourceToolbar>
        <div className={`${resourceStyles.body} ${pageStyles.contentPadding}`}>
          <AllConnectionsUsage c={c} />
        </div>
      </ResourcePage>
    );
  return (
    <AccountsView
      c={c}
      sessions={sessions}
      projects={projects}
      sessionsLoading={sessionsLoading}
      selected={account}
      select={(alias) => void navigate(accountLocation(alias))}
      toolbar={scope}
    />
  );
}
