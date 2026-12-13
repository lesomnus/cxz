import { useContext } from "react";
import { WorkspaceInventories } from "#src/app/workspace-connections.ts";
import { ConnectionScope } from "#src/shared/navigation/resource-route.ts";
import { projectIconName } from "#src/shared/components/project-icon.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { PrefixValueMenu } from "@lesomnus/nox";
import type { Project } from "#gen/cxz/project_pb";
import { Icon } from "#src/shared/icons/icon.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./project-picker.module.css";

export function WorkspaceProjectPicker({
  projects,
  value,
  loading,
  choose,
}: {
  projects: readonly Project[];
  value: string;
  loading?: boolean;
  choose: (project: Project, connection: string) => void;
}) {
  const inventories = useContext(WorkspaceInventories);
  const current = useContext(ConnectionScope);
  const scopes = inventories?.length
    ? inventories.map(({ handle, inventory }) => ({
        handle,
        projects: handle === current ? projects : inventory.projects,
      }))
    : [{ handle: current, projects }];
  const scoped = scopes.length > 1;
  const choices = scopes.flatMap(({ handle, projects }) =>
    projects.map((project) => ({
      project,
      handle,
      value: scoped ? `${handle}/${projectId(project)}` : projectId(project),
      group: scoped ? handle : undefined,
    })),
  );
  return (
    <ProjectPicker
      projects={projects}
      choices={choices}
      value={value && scoped ? `${current}/${value}` : value}
      loading={
        loading ||
        inventories?.some(({ inventory }) => inventory.loading.projects)
      }
      choose={(value) => {
        const choice = choices.find((choice) => choice.value === value);
        if (choice) choose(choice.project, choice.handle);
      }}
    />
  );
}

export function ProjectPicker({
  projects,
  value,
  choices = projects.map((project) => ({ project, value: projectId(project) })),
  loading = false,
  allowAll = false,
  choose,
}: {
  projects: readonly Project[];
  value: string;
  loading?: boolean;
  allowAll?: boolean;
  choices?: { project: Project; value: string; group?: string }[];
  choose: (value: string) => void;
}) {
  useLocale();
  const selected = choices.find((choice) => choice.value === value)?.project;
  const all = allowAll ? [{ value: "", label: t("All projects") }] : [];
  const options = choices.map(({ project, value, group }) => ({
    value,
    label: project.name || project.alias,
    icon: (
      <Icon
        name={projectIconName(project) ?? "projects"}
        size="var(--ui-icon-size-small)"
      />
    ),
    searchText: `${project.alias} ${project.workspace} ${group ?? ""}`,
  }));
  const labels = new Set(choices.map(({ group }) => group).filter(Boolean));
  const groups = labels.size
    ? [
        ...(all.length ? [{ items: all }] : []),
        ...[...labels].map((label) => ({
          label,
          items: options.filter((_, index) => choices[index]?.group === label),
        })),
      ]
    : undefined;
  return (
    <div className={styles.picker}>
      <PrefixValueMenu
        className={styles.field}
        prefix={<Icon name={projectIconName(selected) ?? "projects"} />}
        label={t("Select project")}
        value={value}
        valueIcon={null}
        menuClassName={styles.menu}
        display={
          selected
            ? selected.name || selected.alias
            : loading
              ? t("Loading projects…")
              : allowAll && !value
                ? t("All projects")
                : t("Select project")
        }
        options={[...all, ...options]}
        groups={groups}
        searchable
        disabled={!allowAll && !choices.length}
        choose={choose}
      />
    </div>
  );
}
