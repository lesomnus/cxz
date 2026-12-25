import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
  ValueMenu,
} from "@lesomnus/nox";
import type { Project } from "#gen/cxz/project_pb";
import { projectId } from "#src/shared/api/project-id.ts";
import { ProjectPicker } from "#src/shared/components/project-picker.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { t } from "#src/shared/i18n/i18n.ts";
import {
  SettingsList,
  SettingsListNote,
  SettingsRowName,
} from "./settings-table";
import styles from "./settings-table.module.css";

export type ProjectActivation = {
  id: string;
  name: string;
  detail?: string;
  /** What the project sees while it has not decided for itself. */
  inherited: boolean;
  /** The project's own decision. */
  decision?: boolean;
};

/** What one project turned on or off for itself, against the Manager's defaults. */
export function ProjectActivations({
  id,
  summary,
  projects,
  project,
  chooseProject,
  loading,
  items,
  busy,
  decide,
}: {
  id: string;
  summary: string;
  projects: readonly Project[];
  project?: Project;
  chooseProject: (id: string) => void;
  loading?: boolean;
  /** Absent while they are read. */
  items?: readonly ProjectActivation[];
  /** The item whose decision is on its way. */
  busy?: string;
  /** Without a decision the project follows the default again. */
  decide: (item: ProjectActivation, decision?: boolean) => void;
}) {
  return (
    <SettingsList
      id={id}
      title={t("In a project")}
      summary={summary}
      action={
        <ProjectPicker
          projects={projects}
          value={projectId(project)}
          loading={loading}
          choose={chooseProject}
        />
      }
    >
      {!project ? (
        !loading && <SettingsListNote>{t("No projects yet.")}</SettingsListNote>
      ) : !items ? (
        <SettingsListNote>{t("Loading…")}</SettingsListNote>
      ) : (
        <TableSection>
          <Table
            className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
            aria-labelledby={id}
            stickyHeader={false}
          >
            <colgroup>
              <col />
              <col className={styles.decisionColumn} />
            </colgroup>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Name")}</TableHead>
                <TableHead>{t("In this project")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => (
                <TableRow key={item.id}>
                  <SettingsRowName name={item.name} detail={item.detail} />
                  <TableCell>
                    <ValueMenu
                      label={t("{name} in this project", { name: item.name })}
                      value={
                        item.decision === undefined ? "" : String(item.decision)
                      }
                      disabled={busy === item.id}
                      options={[
                        {
                          value: "",
                          label: item.inherited
                            ? t("Default (on)")
                            : t("Default (off)"),
                          muted: true,
                        },
                        { value: "true", label: t("On") },
                        { value: "false", label: t("Off") },
                      ]}
                      choose={(value) =>
                        decide(item, value ? value === "true" : undefined)
                      }
                    />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </TableSection>
      )}
    </SettingsList>
  );
}
