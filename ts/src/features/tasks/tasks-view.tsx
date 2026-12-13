import { ToolbarIconButton } from "#src/shared/components/toolbar-icon-button.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { useProject } from "#src/shared/api/use-project.ts";
import { projectId as projectUUID } from "#src/shared/api/project-id.ts";
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useBlocker } from "@tanstack/react-router";
import { Id } from "@lesomnus/payday/pdid";
import { Button } from "@lesomnus/nox";
import type { Project } from "#gen/cxz/project_pb";
import type { Session } from "#gen/cxz/session_pb";
import type { Task } from "#gen/cxz/task_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { WorkspaceProjectPicker } from "#src/shared/components/project-picker.tsx";
import { SessionPicker } from "#src/shared/components/session-picker.tsx";
import { useProjectTasks } from "./task-catalog";
import { TaskTable } from "./task-table";
import { TaskDialog } from "./task-dialog";
import { TaskDetailPage } from "./task-detail-page";
import { ListDetailPages } from "@lesomnus/nox";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { tableTasks, taskKey } from "./task-model";
import { TaskPrioritySymbol } from "./task-indicators";
import { ResourceSearch } from "#src/shared/components/resource-search.tsx";
import { useResourceSearch } from "#src/shared/components/use-resource-search.ts";
import searchStyles from "#src/shared/components/resource-search.module.css";
import { t } from "#src/shared/i18n/i18n.ts";
import { PanelScroll } from "#src/shared/components/panel-scroll.tsx";
import {
  ResourceLayout,
  ResourcePage,
  ResourceToolbar,
} from "#src/shared/components/resource-layout.tsx";
import pageStyles from "#src/shared/components/resource-page.module.css";
import styles from "./tasks.module.css";
import {
  matchesResource,
  resourceHandle,
} from "#src/shared/navigation/resource-route.ts";

export type TaskSelection = {
  project?: string;
  task?: string;
  assignee?: string;
  run?: string;
};
export function TasksView({
  c,
  projects,
  sessions,
  projectsLoading = false,
  sessionsLoading = false,
  selection,
  select,
}: {
  c: Connection;
  projects: Project[];
  sessions: Session[];
  projectsLoading?: boolean;
  sessionsLoading?: boolean;
  selection: TaskSelection;
  select: (
    value: TaskSelection,
    options?: { replace?: boolean; connection?: string },
  ) => void;
}) {
  const resolved = useProject(c, projects, selection.project);
  const needsProject =
    !!selection.task && !selection.project && projects.length > 1;
  const project = needsProject ? undefined : resolved;
  const projectId = projectUUID(project) ?? "";
  const state = useProjectTasks(c, projectId);
  const search = useResourceSearch();
  const searchItems = useMemo(
    () =>
      tableTasks(state.tasks, selection.assignee, selection.run).map(
        (task) => ({
          id: taskKey(task),
          title: task.name || task.alias,
          text: [
            task.name,
            task.alias,
            task.desc,
            ...Object.entries(task.labels).map(
              ([key, value]) => `${key}=${value}`,
            ),
          ]
            .filter(Boolean)
            .join("\n"),
          date: task.dateUpdated ?? task.dateCreated,
          icon: <TaskPrioritySymbol priority={task.priority} />,
        }),
      ),
    [state.tasks, selection.assignee, selection.run],
  );
  const remembered = useRef<
    { handle?: string; project: string; id: string } | undefined
  >(undefined);
  const selectedTask =
    state.tasks.find(
      (task) =>
        !!selection.task &&
        (matchesResource(task, selection.task) ||
          taskKey(task) === selection.task),
    ) ??
    (remembered.current?.handle === selection.task &&
    remembered.current?.project === projectId
      ? state.tasks.find((task) => taskKey(task) === remembered.current?.id)
      : undefined);
  if (selectedTask)
    remembered.current = {
      handle: selection.task,
      project: projectId,
      id: taskKey(selectedTask),
    };
  const selectedTaskId = selectedTask
    ? new Id(selectedTask.id).toString()
    : selection.task;
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [editorRevision, setEditorRevision] = useState(0);
  const dirtyRef = useRef(false);
  const detailOpen = !!(project && selection.task);
  const detailActive = useRef(detailOpen);
  detailActive.current = detailOpen;
  const onDirtyChange = useCallback((value: boolean) => {
    dirtyRef.current = value && detailActive.current;
    setDirty(dirtyRef.current);
  }, []);
  useLayoutEffect(() => {
    if (!detailOpen) onDirtyChange(false);
  }, [detailOpen, onDirtyChange]);
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) =>
      !!selection.task &&
      dirtyRef.current &&
      (current.pathname !== next.pathname ||
        JSON.stringify(current.search) !== JSON.stringify(next.search)),
    enableBeforeUnload: dirty,
    withResolver: true,
  });
  const open = (task: Task) => {
    if (!detailActive.current) return;
    select(
      {
        ...selection,
        project: project && resourceHandle(project),
        task: resourceHandle(task),
      },
      { replace: true },
    );
  };
  const close = () => {
    setAdding(false);
    if (selection.task)
      select({
        ...selection,
        project: project && resourceHandle(project),
        task: undefined,
      });
  };
  return (
    <>
      <ResourcePage
        ref={search.area}
        className={searchStyles.page}
        aria-label="Project tasks"
      >
        <ResourceToolbar
          aria-label="Task toolbar"
          actions={
            <>
              <ToolbarIconButton
                ref={search.trigger}
                icon="search"
                label={t("Search tasks")}
                disabled={!project}
                aria-pressed={search.open}
                aria-keyshortcuts="Shift+F Control+Shift+F Meta+Shift+F"
                onClick={search.show}
              />
              <ToolbarIconButton
                icon="add"
                label="Add task"
                disabled={!project}
                onClick={() => setAdding(true)}
              />
            </>
          }
        >
          <WorkspaceProjectPicker
            projects={projects}
            value={projectId}
            loading={projectsLoading}
            choose={(project, connection) => {
              setAdding(false);
              select(
                {
                  project: resourceHandle(project),
                  ...(needsProject ? { task: selection.task } : {}),
                },
                { connection },
              );
            }}
          />
          <SessionPicker
            sessions={sessions}
            project={projectId}
            value={selection.assignee}
            loading={sessionsLoading}
            suffix={selection.run ? " · This run" : ""}
            getValue={(session) => session.runtimeId}
            choose={(assignee) =>
              select({
                ...selection,
                assignee: assignee || undefined,
                run: undefined,
              })
            }
          />
        </ResourceToolbar>
        <ListDetailPages
          key={projectId}
          scope={c}
          open={detailOpen}
          list={
            <PanelScroll
              className={styles.body}
              contentClassName={pageStyles.contentPadding}
              horizontalScrollbar
              scrollbarLabel="Scroll tasks"
            >
              <ResourceLayout className={styles.content}>
                {project ? (
                  <>
                    {state.loading && !state.tasks.length && (
                      <p role="status" className={styles.message}>
                        Loading tasks…
                      </p>
                    )}
                    {state.error && (
                      <div className={styles.message}>
                        <ErrorNotice as="div" error={state.error}>
                          <p>{state.error}</p>
                          <span>
                            Tasks are stored in the project runtime. Start the
                            project if it is stopped.
                          </span>
                        </ErrorNotice>
                        <Button type="button" onClick={state.refresh}>
                          Retry
                        </Button>
                      </div>
                    )}
                    {(!state.loading || !!state.tasks.length) &&
                      (!state.error || !!state.tasks.length) && (
                        <TaskTable
                          key={JSON.stringify([
                            projectId,
                            selection.assignee,
                            selection.run,
                          ])}
                          tasks={state.tasks}
                          sessions={sessions}
                          sessionsLoading={sessionsLoading}
                          project={project}
                          assignee={selection.assignee}
                          run={selection.run}
                        />
                      )}
                  </>
                ) : (
                  <p className={styles.message}>
                    {projectsLoading
                      ? "Loading projects…"
                      : needsProject
                        ? "Choose a project to open this task."
                        : selection.project
                          ? "Project not found. Choose another project."
                          : "Add a project to start tracking shared work."}
                  </p>
                )}
              </ResourceLayout>
            </PanelScroll>
          }
          detail={
            project && selection.task ? (
              <TaskDetailPage
                c={c}
                project={project}
                tasks={state.tasks}
                sessions={sessions}
                selected={selectedTaskId!}
                latest={selectedTask}
                assignee={selection.assignee}
                run={selection.run}
                open={open}
                close={close}
                saved={open}
                busy={busy}
                setBusy={setBusy}
                onDirtyChange={onDirtyChange}
                editorRevision={editorRevision}
              />
            ) : null
          }
        />
        <ResourceSearch
          search={search}
          items={searchItems}
          label={t("Search tasks")}
          loading={state.loading}
          error={state.error}
          select={(id) => {
            const task = state.tasks.find((task) => taskKey(task) === id);
            if (project && task)
              select(
                {
                  ...selection,
                  project: resourceHandle(project),
                  task: resourceHandle(task),
                },
                { replace: detailOpen },
              );
          }}
        />
      </ResourcePage>
      {project && adding && (
        <TaskDialog
          key={`${projectId}:add`}
          c={c}
          project={project}
          sessions={sessions}
          close={() => setAdding(false)}
          saved={() => setAdding(false)}
        />
      )}
      {blocker.status === "blocked" && (
        <ConfirmationDialog
          title="Discard unsaved changes"
          confirmLabel="Discard changes"
          close={() => blocker.reset?.()}
          failureMessage="Wait for the task request to finish before leaving."
          execute={() => {
            if (busy) return false;
            onDirtyChange(false);
            setEditorRevision((revision) => revision + 1);
            blocker.proceed?.();
            return true;
          }}
        >
          <p>
            This task has unsaved changes. Discard them and leave this task?
          </p>
        </ConfirmationDialog>
      )}
    </>
  );
}
