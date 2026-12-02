import { useMemo, useState } from "react";
import { key } from "@lesomnus/payday/store";
import { Button } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import {
  useWorkspaceInventories,
  type ConnectionInventory,
} from "#src/app/workspace-connections.ts";
import { ConnectionScope } from "#src/shared/navigation/resource-route.ts";
import { useResourceInventory } from "#src/shared/api/resource-inventory.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { listAccounts } from "#src/features/accounts/account-data.ts";
import { SessionTable } from "#src/features/session/table/session-table.tsx";
import { SessionCreate } from "./session-create";
import { useSessionActivity } from "#src/features/session/model/use-session-activity.ts";
import { sortSessionsByActivity } from "#src/features/session/model/session-activity-time.ts";
import { ContainerState, type Project } from "#gen/cxz/project_pb";
import { Icon } from "#src/shared/icons/icon.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { PanelScroll } from "#src/shared/components/panel-scroll.tsx";
import {
  ResourceLayout,
  ResourcePage,
  ResourceToolbar,
} from "#src/shared/components/resource-layout.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "#src/shared/components/resource-page.module.css";

export function SessionLibrary({
  c,
  projects,
  active = true,
}: {
  c: Connection;
  projects: Project[];
  active?: boolean;
}) {
  const [creating, setCreating] = useState(false);
  const inventory = useResourceInventory(c);
  const catalogs = useWorkspaceInventories(c, inventory);
  const [refresh, setRefresh] = useState(0);
  return (
    <ResourcePage aria-label={t("Sessions")}>
      <ResourceToolbar
        actions={
          <>
            <Button
              variant="toolbar"
              aria-label={t("Add session")}
              onClick={() => setCreating(true)}
              disabled={
                !catalogs.some(({ inventory }) => inventory.projects.length)
              }
            >
              <Icon name="add" aria-hidden="true" />
            </Button>
            <Button
              variant="toolbar"
              aria-label={t("Refresh")}
              onClick={() => {
                for (const { connection } of catalogs)
                  connection.inventory.refresh();
                setRefresh((previous) => previous + 1);
              }}
            >
              <Icon name="refresh" aria-hidden="true" />
            </Button>
          </>
        }
      />
      <PanelScroll
        contentClassName={styles.contentPadding}
        scrollbarLabel={t("Session list")}
        horizontalScrollbar
      >
        <ResourceLayout>
          {catalogs.map((catalog) => (
            <ConnectionScope key={catalog.handle} value={catalog.handle}>
              <section
                aria-label={catalogs.length > 1 ? catalog.handle : undefined}
              >
                {catalogs.length > 1 && (
                  <div className={styles.connectionHeading}>
                    {catalog.handle}
                  </div>
                )}
                <SessionLibraryTable
                  catalog={catalog}
                  active={active}
                  refresh={refresh}
                  addSession={() => setCreating(true)}
                />
              </section>
            </ConnectionScope>
          ))}
        </ResourceLayout>
      </PanelScroll>
      {creating && (
        <SessionCreate
          c={c}
          projects={projects}
          catalogs={catalogs}
          centered
          close={() => setCreating(false)}
        />
      )}
    </ResourcePage>
  );
}

function SessionLibraryTable({
  catalog,
  active,
  refresh,
  addSession,
}: {
  catalog: ConnectionInventory;
  active: boolean;
  refresh: number;
  addSession: () => void;
}) {
  const { connection: c, inventory } = catalog;
  const { projects } = inventory;
  const listedSessions = useMemo(() => {
    const currentProjects = new Map(
      projects.map((project) => [key(project.id), project]),
    );
    return inventory.sessions.filter((session) => {
      const project =
        session.project &&
        (currentProjects.get(key(session.project.id)) ?? session.project);
      return project?.status?.containerState !== ContainerState.ABSENT;
    });
  }, [inventory.sessions, projects]);
  const activity = useSessionActivity(c, listedSessions, active);
  const sessions = useMemo(
    () => sortSessionsByActivity(listedSessions, activity),
    [listedSessions, activity],
  );
  const accounts = useRemote((signal) => listAccounts(c, signal), [c], {
    refresh,
  });
  return (
    <>
      {!!(inventory.errors.sessions || accounts.error) && (
        <ErrorNotice
          error={String(inventory.errors.sessions || accounts.error)}
        />
      )}
      <SessionTable
        c={c}
        sessions={sessions}
        accounts={accounts.data ?? []}
        projects={projects}
        loading={inventory.loading.sessions}
        variant="overview"
        showProject
        projectFirst
        navigationIcon="open-project"
        showToolbar={false}
        scroll="page"
        addSession={addSession}
      />
    </>
  );
}
