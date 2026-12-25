import {
  type ReactNode,
  useCallback,
  useContext,
  useMemo,
  useState,
} from "react";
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
import { HubSession } from "#src/app/workspace-connections.ts";
import { HubError } from "#src/shared/api/hub.ts";
import {
  type HubSkill,
  HubSkills,
  type HubSkillStatus,
  type SkillHost,
  unsettled,
} from "#src/shared/api/hub-skills.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import { SkillAddDialog } from "#src/features/skills/skill-add-dialog.tsx";
import { SkillConflictDialog } from "./skill-conflict-dialog";
import { useHubPoll } from "./use-hub-poll";
import styles from "./hub.module.css";

const EVERY_MS = 5_000;
/** While something is on its way to a node that is there. */
const MOVING_MS = 1_000;

/** The skills the hub keeps for a person and brings to each of their nodes. */
export function SkillsSection() {
  const session = useContext(HubSession);
  const api = useMemo(() => new HubSkills(location.origin), []);
  const ask = useCallback((signal: AbortSignal) => api.list(signal), [api]);
  const [moving, setMoving] = useState(false);
  const failed = (error: unknown) => {
    if (error instanceof HubError && error.status === 401) session?.signedOut();
  };
  const {
    value: list,
    error,
    reload,
  } = useHubPoll(ask, moving ? MOVING_MS : EVERY_MS, failed);
  const isMoving = !!list?.skills.some((skill) =>
    skill.nodes.some(({ status }) => status === "pending"),
  );
  if (isMoving !== moving) setMoving(isMoving);

  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<HubSkill>();
  const [removeError, setRemoveError] = useState("");
  const [deciding, setDeciding] = useState<{
    skill: HubSkill;
    host: SkillHost;
    status: HubSkillStatus;
  }>();
  const [busy, setBusy] = useState("");
  const [actionError, setActionError] = useState("");
  const act = async (key: string, run: () => Promise<void>) => {
    if (busy) return;
    setBusy(key);
    setActionError("");
    try {
      await run();
    } catch (error) {
      setActionError(message(error));
      failed(error);
    } finally {
      setBusy("");
      reload();
    }
  };
  const hosts = new Map(list?.nodes.map((node) => [node.id, node]));
  const local = (list?.nodes ?? []).flatMap((host) =>
    host.local.map((skill) => ({ host, skill })),
  );

  return (
    <section className={styles.section} aria-labelledby="hub-skills-title">
      <header className={styles.heading}>
        <div>
          <h2 id="hub-skills-title">{t("Your skills")}</h2>
          <p>
            {t(
              "Kept at this hub and brought to every node of yours. Sessions see a skill from their next start.",
            )}
          </p>
        </div>
        <Button type="button" onClick={() => setAdding(true)}>
          {t("Add skill")}
        </Button>
      </header>
      {error && <ErrorNotice error={error} local />}
      {actionError && <ErrorNotice error={actionError} local />}
      {!list ? (
        !error && (
          <small className={styles.empty} role="status">
            {t("Loading…")}
          </small>
        )
      ) : !list.skills.length ? (
        <small className={styles.empty}>{t("No skills yet.")}</small>
      ) : (
        <SkillsTable
          label={t("Your skills")}
          columns={[t("Name"), t("On by default"), t("Nodes")]}
        >
          {list.skills.map((skill) => (
            <TableRow key={skill.name}>
              <SkillName
                name={skill.name}
                detail={
                  skill.erased ? t("removed from the hub") : skill.description
                }
              />
              <TableCell>
                {!skill.erased && (
                  <Switch
                    label={t("{name} on by default", { name: skill.name })}
                    checked={skill.enabled}
                    pending={busy === `enable:${skill.name}`}
                    onChange={(enabled) =>
                      void act(`enable:${skill.name}`, () =>
                        api.enable(skill.name, enabled),
                      )
                    }
                  />
                )}
              </TableCell>
              <TableCell>
                <SkillNodes
                  skill={skill}
                  hosts={hosts}
                  decide={(host, status) =>
                    setDeciding({ skill, host, status })
                  }
                />
              </TableCell>
              <TableCell className={resourceTableStyles.rowActionCell}>
                {!skill.erased && (
                  <ActionMenu
                    label={t("Controls for {name}", { name: skill.name })}
                    triggerClassName={resourceTableStyles.rowActionTrigger}
                    motion={{ from: "top-right", effect: "reveal" }}
                    items={[
                      {
                        label: t("Remove"),
                        icon: <Icon name="remove" aria-hidden="true" />,
                        danger: true,
                        run: () => {
                          setRemoveError("");
                          setRemoving(skill);
                        },
                      },
                    ]}
                  />
                )}
              </TableCell>
            </TableRow>
          ))}
        </SkillsTable>
      )}
      {list?.nodes
        .filter((host) => host.needs_update)
        .map((host) => (
          <small key={host.id} className={styles.empty}>
            {t(
              "{name} runs a cxz too old for this. Update it there, and its skills follow.",
              { name: host.name },
            )}
          </small>
        ))}
      {!!local.length && (
        <>
          <header className={styles.heading}>
            <div>
              <h2>{t("Skills on one node only")}</h2>
              <p>
                {t(
                  "The hub leaves these alone. Keeping one at the hub brings it to every node of yours, on or off as it is there.",
                )}
              </p>
            </div>
          </header>
          <SkillsTable
            label={t("Skills on one node only")}
            columns={[t("Name"), t("Default"), t("Node")]}
          >
            {local.map(({ host, skill }) => (
              <TableRow key={`${host.id}/${skill.name}`}>
                <SkillName name={skill.name} detail={skill.description} />
                <TableCell>{skill.enabled ? t("on") : t("off")}</TableCell>
                <TableCell>{host.name}</TableCell>
                <TableCell className={resourceTableStyles.rowActionCell}>
                  <ActionMenu
                    label={t("Controls for {name}", { name: skill.name })}
                    triggerClassName={resourceTableStyles.rowActionTrigger}
                    motion={{ from: "top-right", effect: "reveal" }}
                    items={[
                      {
                        label: t("Keep at the hub"),
                        icon: <Icon name="upload" aria-hidden="true" />,
                        run: () =>
                          void act(`adopt:${skill.name}`, () =>
                            api.adopt(skill.name, host.id),
                          ),
                      },
                    ]}
                  />
                </TableCell>
              </TableRow>
            ))}
          </SkillsTable>
        </>
      )}
      {adding && (
        <SkillAddDialog
          has={(name) =>
            !!list?.skills.some((skill) => !skill.erased && skill.name === name)
          }
          store={async ({ name, files }, enabled) => {
            try {
              await api.put(name, files, enabled);
            } catch (error) {
              failed(error);
              throw error;
            }
            reload();
          }}
          replaceNote={(name) =>
            t(
              "The hub already has {name}. This replaces it, on every node of yours too.",
              { name },
            )
          }
          enabledHint={t(
            "Its name and description then reach every session on every node, unless a project or session decides otherwise.",
          )}
          close={() => setAdding(false)}
        />
      )}
      {deciding && (
        <SkillConflictDialog
          {...deciding}
          resolve={async (use) => {
            await api.resolve(deciding.skill.name, deciding.host.id, use);
            reload();
          }}
          failed={failed}
          close={() => setDeciding(undefined)}
        />
      )}
      {removing && (
        <ConfirmationDialog
          title={t("Remove skill")}
          confirmLabel={t("Remove")}
          failureMessage={removeError || undefined}
          execute={async () => {
            try {
              await api.remove(removing.name);
            } catch (error) {
              // Removed elsewhere first, which is what was asked for.
              if (!(error instanceof HubError && error.status === 404)) {
                setRemoveError(message(error));
                failed(error);
                return false;
              }
            }
            reload();
            return true;
          }}
          close={() => setRemoving(undefined)}
        >
          {t(
            "Remove {name}? It is deleted from the hub and from every node of yours, also from one that attaches later. A node where it was changed keeps it.",
            { name: removing.name },
          )}
        </ConfirmationDialog>
      )}
    </section>
  );
}

function message(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

function SkillsTable({
  label,
  columns,
  children,
}: {
  label: string;
  columns: readonly string[];
  children: ReactNode;
}) {
  return (
    <TableSection>
      <Table
        className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
        aria-label={label}
        stickyHeader={false}
      >
        <colgroup>
          <col />
          <col className={styles.switchColumn} />
          <col className={styles.nodesColumn} />
          <col className={styles.actionsColumn} />
        </colgroup>
        <TableHeader>
          <TableRow>
            {columns.map((column) => (
              <TableHead key={column}>{column}</TableHead>
            ))}
            <TableHead aria-label={t("Actions")} />
          </TableRow>
        </TableHeader>
        <TableBody>{children}</TableBody>
      </Table>
    </TableSection>
  );
}

function SkillName({ name, detail }: { name: string; detail: string }) {
  return (
    <TableHead scope="row">
      <span className={resourceTableStyles.identity}>
        <span className={resourceTableStyles.identityTitle} title={name}>
          {name}
        </span>
        <span className={resourceTableStyles.identityDetail} title={detail}>
          {detail}
        </span>
      </span>
    </TableHead>
  );
}

function SkillNodes({
  skill,
  hosts,
  decide,
}: {
  skill: HubSkill;
  hosts: ReadonlyMap<string, SkillHost>;
  decide: (host: SkillHost, status: HubSkillStatus) => void;
}) {
  if (!skill.nodes.length) return "—";
  const rest = unsettled(skill);
  const synced = skill.nodes.length - rest.length;
  return (
    <ul className={styles.skillNodes}>
      {rest.map(({ node, status, error }) => {
        const host = hosts.get(node);
        if (!host) return null;
        const text = `${host.name}: ${statusText(status)}`;
        return (
          <li key={node}>
            {status === "conflict" || status === "kept" ? (
              <Button
                type="button"
                className={styles.name}
                onClick={() => decide(host, status)}
              >
                {text}
              </Button>
            ) : (
              <>
                {text}
                {error && <span className={styles.hint}>{error}</span>}
              </>
            )}
          </li>
        );
      })}
      {synced > 0 && (
        <li>
          {rest.length
            ? t("synced on {count} more", { count: synced })
            : t("synced")}
        </li>
      )}
    </ul>
  );
}

function statusText(status: HubSkillStatus) {
  switch (status) {
    case "synced":
      return t("synced");
    case "pending":
      return t("on its way");
    case "conflict":
      return t("changed there");
    case "kept":
      return t("keeps its own");
    case "failed":
      return t("did not take it");
    case "needs_update":
      return t("needs an update of cxz");
    case "detached":
      return t("once it attaches");
  }
}
