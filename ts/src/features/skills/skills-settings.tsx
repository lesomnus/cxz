import { useCallback, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  ActionMenu,
  Button,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
} from "@lesomnus/nox";
import type { Skill } from "#gen/cxz/skill_pb";
import { ProjectActivations } from "#src/features/settings/components/project-activations.tsx";
import {
  SettingsList,
  SettingsListNote,
  SettingsRowName,
} from "#src/features/settings/components/settings-table.tsx";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import { SettingsTopicSection } from "#src/features/settings/components/settings-topic-section.tsx";
import type { Connection } from "#src/shared/api/connection.ts";
import type { HubSkillStatus } from "#src/shared/api/hub-skills.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import {
  type SkillContents,
  skillContents,
} from "#src/shared/api/skill-upload.ts";
import { useResourceInventory } from "#src/shared/api/resource-inventory.ts";
import { useWatchedRows } from "#src/shared/api/watched-rows.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { DateTime } from "#src/shared/components/date-time.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import type {
  SkillArchive,
  SkillToStore,
} from "#src/shared/content/skill-files.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { Icon } from "#src/shared/icons/icon.tsx";
import { RepositoryInstructions } from "./repository-instructions";
import { SkillAddDialog } from "./skill-add-dialog";
import {
  decisionOf,
  isHeld,
  originOf,
  projectSkills,
  saveSkill,
  skillRef,
  withSource,
} from "./skill-data";
import { SkillFilesDialog } from "./skill-files-dialog";
import { useHubHold } from "./use-hub-hold";
import styles from "./skills.module.css";

const message = (error: unknown) => ConnectError.from(error).rawMessage;
// Failures are shown here, where somebody is looking.
const attended = errorNotificationOptions(false);

/** The library of the selected connection's Manager, and who sees what of it. */
export function SkillsSettings({ c }: { c: Connection }) {
  useLocale();
  const library = useWatchedRows(
    useCallback(
      (signal: AbortSignal) => c.skills.watch({}, { signal, ...attended }),
      [c],
    ),
  );
  const activations = useWatchedRows(
    useCallback(
      (signal: AbortSignal) =>
        c.skillActivations.watch({}, { signal, ...attended }),
      [c],
    ),
  );
  const inventory = useResourceInventory(c);
  const hub = useHubHold();
  const [chosen, choose] = useState("");
  const [adding, setAdding] = useState<{ again?: Skill }>();
  const [opened, setOpened] = useState<string>();
  const [removing, setRemoving] = useState<Skill>();
  const [removeError, setRemoveError] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  const skills = library.rows
    ? [...library.rows].sort((a, b) => a.name.localeCompare(b.name))
    : undefined;
  const project =
    inventory.projects.find((item) => projectId(item) === chosen) ??
    inventory.projects[0];

  async function act(key: string, run: () => Promise<void>) {
    if (busy) return;
    setBusy(key);
    setError("");
    try {
      await run();
    } catch (error) {
      setError(message(error));
    } finally {
      setBusy("");
    }
  }
  const saved = (skill: Skill) => library.apply(skill.id, skill);
  async function inspect(
    archive: SkillArchive,
    sourcePath?: string,
    digest?: string,
  ) {
    try {
      return await withSource(c, archive, digest, (source) =>
        c.skills.inspect({ source, sourcePath }, attended),
      );
    } catch (error) {
      throw new Error(tooOld(error) ?? message(error));
    }
  }
  async function store(skill: SkillToStore, enabled?: boolean) {
    const { name } = skill;
    const current = skills?.find((skill) => skill.name === name);
    const keep = (contents: SkillContents) =>
      current
        ? c.skills.patch({
            ref: skillRef(name),
            ...contents,
            dateUpdated: current.dateUpdated,
          })
        : c.skills.add({ name, ...contents, enabled });
    try {
      saved(
        "files" in skill
          ? await keep(await skillContents(c, skill.files))
          : await withSource(c, skill.archive, skill.digest, (source) =>
              keep({ source, sourcePath: skill.path }),
            ),
      );
    } catch (error) {
      throw new Error(message(error));
    }
  }
  async function download(name: string) {
    try {
      const { body } = await c.skills.export(skillRef(name), attended);
      if (body.case === "embedded")
        saveSkill(
          name,
          new Blob([new Uint8Array(body.value)], { type: "application/zip" }),
        );
    } catch (error) {
      throw new Error(tooOld(error) ?? message(error));
    }
  }
  async function decide(skill: string, decision?: boolean) {
    const current = decisionOf(
      activations.rows ?? [],
      skill,
      projectId(project),
    );
    if (decision === undefined) {
      if (!current) return;
      await c.skillActivations.erase({
        key: { case: "id", value: current.id },
      });
      activations.apply(current.id);
      return;
    }
    const next = current
      ? await c.skillActivations.patch({
          ref: { key: { case: "id", value: current.id } },
          enabled: decision,
          dateUpdated: current.dateUpdated,
        })
      : await c.skillActivations.add({
          skill: skillRef(skill),
          project: { key: { case: "id", value: project!.id } },
          enabled: decision,
        });
    activations.apply(next.id, next);
  }
  const failure = library.error ?? activations.error;
  const element = useReservedHeight<HTMLElement>(
    `skills ${c.baseUrl}`,
    loadState(library.unsupported || !!skills, failure),
    470,
  );

  return (
    <SettingsTopicSection
      ref={element}
      topic="skills"
      title={t("Skills")}
      summary={t(
        "Agent Skills kept by this Manager, for its projects and sessions.",
      )}
    >
      {library.unsupported ? (
        <SettingsListNote>
          {t("This Manager does not offer its skills. Update cxz there.")}
        </SettingsListNote>
      ) : (
        <>
          <SettingsList
            id="skills-library"
            title={t("Library")}
            summary={t(
              "Sessions see a change from their next agent start. A running agent is never restarted.",
            )}
            action={
              <Button
                type="button"
                disabled={!skills}
                onClick={() => setAdding({})}
              >
                {t("Add skill")}
              </Button>
            }
          >
            {hub.node && (
              <SettingsListNote>
                {t(
                  "This machine is a node of the hub. Skills kept at the hub are switched, changed and removed there.",
                )}{" "}
                <Button
                  type="button"
                  className={styles.link}
                  onClick={() =>
                    document
                      .getElementById("hub-skills-title")
                      ?.scrollIntoView({ block: "start" })
                  }
                >
                  {t("Your skills")}
                </Button>
              </SettingsListNote>
            )}
            {!!failure && <ErrorNotice error={message(failure)} local />}
            {error && <ErrorNotice error={error} local />}
            {!skills ? (
              !failure && <SettingsListNote>{t("Loading…")}</SettingsListNote>
            ) : !skills.length ? (
              <SettingsListNote>{t("No skills yet.")}</SettingsListNote>
            ) : (
              <TableSection>
                <Table
                  className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
                  aria-label={t("Skills")}
                  stickyHeader={false}
                >
                  <colgroup>
                    <col />
                    <col className={styles.defaultColumn} />
                    <col className={styles.updatedColumn} />
                    <col className={styles.actionsColumn} />
                  </colgroup>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("Name")}</TableHead>
                      <TableHead>{t("Default")}</TableHead>
                      <TableHead className={styles.updated}>
                        {t("Updated")}
                      </TableHead>
                      <TableHead aria-label={t("Actions")} />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {skills.map((skill) => {
                      const { name } = skill;
                      const status = hub.held?.get(name);
                      const held = isHeld(status);
                      return (
                        <TableRow key={name}>
                          <SettingsRowName
                            name={name}
                            detail={detailOf(skill, status)}
                          />
                          <TableCell>
                            <Switch
                              label={t("{name} on by default", { name })}
                              checked={skill.enabled}
                              disabled={held}
                              pending={busy === `default:${name}`}
                              onChange={(enabled) =>
                                void act(`default:${name}`, async () =>
                                  saved(
                                    await c.skills.patch({
                                      ref: skillRef(name),
                                      enabled,
                                      dateUpdated: skill.dateUpdated,
                                    }),
                                  ),
                                )
                              }
                            />
                          </TableCell>
                          <TableCell className={styles.updated}>
                            <span className={resourceTableStyles.identity}>
                              <DateTime value={skill.dateUpdated} />
                              <span
                                className={resourceTableStyles.identityDetail}
                                title={digestsOf(skill)}
                              >
                                {shortDigest(skill.digest)}
                              </span>
                            </span>
                          </TableCell>
                          <TableCell
                            className={resourceTableStyles.rowActionCell}
                          >
                            <ActionMenu
                              label={t("Controls for {name}", { name })}
                              triggerClassName={
                                resourceTableStyles.rowActionTrigger
                              }
                              motion={{ from: "top-right", effect: "reveal" }}
                              items={[
                                {
                                  label: held
                                    ? t("View files")
                                    : t("Edit files"),
                                  icon: (
                                    <Icon name="folder" aria-hidden="true" />
                                  ),
                                  run: () => setOpened(name),
                                },
                                {
                                  label: t("Download"),
                                  icon: (
                                    <Icon name="download" aria-hidden="true" />
                                  ),
                                  run: () =>
                                    void act(`download:${name}`, () =>
                                      download(name),
                                    ),
                                },
                                ...(!held && originOf(skill)?.url
                                  ? [
                                      {
                                        label: t("Look for an update"),
                                        icon: (
                                          <Icon
                                            name="refresh"
                                            aria-hidden="true"
                                          />
                                        ),
                                        run: () => setAdding({ again: skill }),
                                      },
                                    ]
                                  : []),
                                ...(held
                                  ? []
                                  : [
                                      {
                                        label: t("Remove"),
                                        icon: (
                                          <Icon
                                            name="remove"
                                            aria-hidden="true"
                                          />
                                        ),
                                        danger: true,
                                        run: () => {
                                          setRemoveError("");
                                          setRemoving(skill);
                                        },
                                      },
                                    ]),
                              ]}
                            />
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </TableSection>
            )}
          </SettingsList>
          {!!skills?.length && (
            <ProjectActivations
              id="skills-project"
              summary={t(
                "A project follows the default until it decides for itself. A session may still decide otherwise, with cxz skill enable --session.",
              )}
              projects={inventory.projects}
              project={project}
              chooseProject={choose}
              loading={inventory.loading.projects}
              items={
                activations.rows &&
                projectSkills(skills, activations.rows, projectId(project))
              }
              busy={busy.replace(/^project:/, "")}
              decide={({ id }, decision) =>
                void act(`project:${id}`, () => decide(id, decision))
              }
            />
          )}
          <RepositoryInstructions
            c={c}
            projects={inventory.projects}
            project={project}
            chooseProject={choose}
            loading={inventory.loading.projects}
          />
        </>
      )}
      {adding && (
        <SkillAddDialog
          has={(name) => !!skills?.some((skill) => skill.name === name)}
          store={store}
          inspect={inspect}
          fetches
          from={adding.again && againFrom(adding.again)}
          replaceNote={(name) =>
            t("{name} is in the library already. This replaces it whole.", {
              name,
            })
          }
          enabledHint={t(
            "Its name and description then reach every session here, unless a project or session decides otherwise.",
          )}
          close={() => setAdding(undefined)}
        />
      )}
      {opened !== undefined && (
        <SkillFilesDialog
          c={c}
          name={opened}
          readOnly={isHeld(hub.held?.get(opened))}
          saved={saved}
          close={() => setOpened(undefined)}
        />
      )}
      {removing && (
        <ConfirmationDialog
          title={t("Remove skill")}
          confirmLabel={t("Remove")}
          failureMessage={removeError || undefined}
          execute={async () => {
            try {
              await c.skills.erase(skillRef(removing.name));
            } catch (error) {
              setRemoveError(message(error));
              return false;
            }
            library.apply(removing.id);
            return true;
          }}
          close={() => setRemoving(undefined)}
        >
          {t(
            "Remove {name}? Its files and what projects and sessions decided about it are deleted, which cannot be undone.",
            { name: removing.name },
          )}
        </ConfirmationDialog>
      )}
    </SettingsTopicSection>
  );
}

function detailOf(skill: Skill, status?: HubSkillStatus) {
  const desc = skill.dropped.length
    ? `${t("left out for Claude: {keys}", { keys: skill.dropped.join(", ") })} · ${skill.desc}`
    : skill.desc;
  const url = originOf(skill)?.url;
  if (!status)
    return skill.hub
      ? `${t("brought by a hub")} · ${desc}`
      : url
        ? `${desc} · ${t("from {url}", { url })}`
        : desc;
  const where = isHeld(status)
    ? t("kept at the hub")
    : status === "conflict"
      ? t("changed here, decide at the hub")
      : t("differs from the hub's");
  return `${where} · ${desc}`;
}

/** Enough of a digest to compare two by eye. */
const shortDigest = (digest: string) =>
  digest.replace(/^sha256:/, "").slice(0, 12);

/** The contents' digest, and that of the archive they came in. */
function digestsOf(skill: Skill) {
  const from = originOf(skill);
  return from
    ? `${skill.digest}\n${t("Archive")} ${from.digest}`
    : skill.digest;
}

function againFrom(skill: Skill) {
  const { url, digest } = originOf(skill)!;
  return { name: skill.name, url, digest, path: skill.sourcePath };
}

const tooOld = (error: unknown) =>
  ConnectError.from(error).code === Code.Unimplemented
    ? t("This Manager is too old for skill archives. Update cxz there.")
    : undefined;
