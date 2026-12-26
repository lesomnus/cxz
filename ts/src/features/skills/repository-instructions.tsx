import { useEffect, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
  ValueMenu,
} from "@lesomnus/nox";
import type {
  RepositoryContents,
  RepositoryInstructionsPolicy,
} from "#gen/cxz/installation_pb";
import type { Project } from "#gen/cxz/project_pb";
import {
  SettingsList,
  SettingsListNote,
  SettingsRowName,
} from "#src/features/settings/components/settings-table.tsx";
import tableStyles from "#src/features/settings/components/settings-table.module.css";
import type { Connection } from "#src/shared/api/connection.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { ProjectPicker } from "#src/shared/components/project-picker.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  repositoryDecision,
  repositoryItemDetail,
  repositoryItemState,
  repositoryStateNote,
} from "./repository-data";

const attended = errorNotificationOptions(false);
const message = (error: unknown) => ConnectError.from(error).rawMessage;

/** What projects' repositories bring to Claude, and whether they may. */
export function RepositoryInstructions({
  c,
  projects,
  project,
  chooseProject,
  loading,
}: {
  c: Connection;
  projects: readonly Project[];
  project?: Project;
  chooseProject: (id: string) => void;
  loading?: boolean;
}) {
  useLocale();
  const [policy, setPolicy] = useState<RepositoryInstructionsPolicy>();
  const [contents, setContents] = useState<RepositoryContents>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const id = projectId(project);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    c.installation.repositoryInstructions({}, { signal, ...attended }).then(
      (value) => !signal.aborted && setPolicy(value),
      (error) => !signal.aborted && setError(error),
    );
    return () => controller.abort();
  }, [c]);

  // Asked again after a change, which the project was told by then.
  useEffect(() => {
    setContents(undefined);
    if (!policy || !project) return;
    const controller = new AbortController();
    const { signal } = controller;
    c.installation
      .inspectRepository({ project: project.id }, { signal, ...attended })
      .then(
        (value) => !signal.aborted && setContents(value),
        (error) => !signal.aborted && setError(error),
      );
    return () => controller.abort();
    // The project's other fields change as it is used.
  }, [c, id, policy]);

  // An older Manager gives its sessions nothing of the repository.
  if (!policy && ConnectError.from(error).code === Code.Unimplemented)
    return null;

  async function save(enabled?: boolean, of?: Project) {
    setBusy(true);
    setError(undefined);
    try {
      setPolicy(
        await c.installation.saveRepositoryInstructions(
          { project: of?.id, enabled },
          attended,
        ),
      );
    } catch (error) {
      setError(error);
    } finally {
      setBusy(false);
    }
  }
  const decision = policy && repositoryDecision(policy, project);
  const note = contents && repositoryStateNote(contents);

  return (
    <SettingsList
      id="skills-repository"
      title={t("From the repository")}
      summary={t(
        "Claude is given the CLAUDE.md, skills, commands and agents a project's repository has, but never its settings, hooks or MCP servers. Codex reads its own files there by itself.",
      )}
      action={
        <ProjectPicker
          projects={projects}
          value={id}
          loading={loading}
          choose={chooseProject}
        />
      }
    >
      {!!error && <ErrorNotice error={message(error)} local />}
      {!policy ? (
        !error && <SettingsListNote>{t("Loading…")}</SettingsListNote>
      ) : (
        <TableSection>
          <Table
            className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
            aria-labelledby="skills-repository"
            stickyHeader={false}
          >
            <colgroup>
              <col />
              <col className={tableStyles.decisionColumn} />
            </colgroup>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Name")}</TableHead>
                <TableHead>{t("Given to Claude")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow>
                <SettingsRowName
                  name={t("Every project")}
                  detail={t("Unless it decides for itself.")}
                />
                <TableCell>
                  <Switch
                    label={t("Repository instructions on by default")}
                    checked={policy.enabled}
                    pending={busy}
                    onChange={(enabled) => void save(enabled)}
                  />
                </TableCell>
              </TableRow>
              {project && (
                <TableRow>
                  <SettingsRowName
                    name={t("In this project")}
                    detail={project.name}
                  />
                  <TableCell>
                    <ValueMenu
                      label={t("Repository instructions in this project")}
                      value={decision === undefined ? "" : String(decision)}
                      disabled={busy}
                      options={[
                        {
                          value: "",
                          label: policy.enabled
                            ? t("Default (on)")
                            : t("Default (off)"),
                          muted: true,
                        },
                        { value: "true", label: t("On") },
                        { value: "false", label: t("Off") },
                      ]}
                      choose={(value) =>
                        void save(value ? value === "true" : undefined, project)
                      }
                    />
                  </TableCell>
                </TableRow>
              )}
              {contents?.items.map((item) => (
                <TableRow key={`${item.kind}:${item.path}`}>
                  <SettingsRowName
                    name={item.name}
                    detail={repositoryItemDetail(item)}
                  />
                  <TableCell>{repositoryItemState(item)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </TableSection>
      )}
      {note && <SettingsListNote>{note}</SettingsListNote>}
    </SettingsList>
  );
}
