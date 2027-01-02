import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
  ScrollArea,
  ValueMenu,
} from "@lesomnus/nox";
import type { Project } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import type { RoutableConnection } from "#src/shared/api/routable-connections.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import {
  accountOption,
  listAccounts,
} from "#src/features/accounts/account-data.ts";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { ConnectionIcon } from "#src/shared/components/connection-icon.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { validateSessionField } from "#src/features/session/model/session-edit.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./session-fork.module.css";

/** Empty means what a fork has always meant: the parent's project and account. */
export type ForkTarget = {
  project: string;
  account: string;
  name: string;
  alias: string;
};

/**
 * Where a fork's child goes. Of the four answers only two have to be given: a
 * child has to live somewhere, while a title and a handle it can be without --
 * the conversation already has a title, and the server keeps a list of unused
 * words. So the two that must be answered are marked, and the two that need not
 * be say in their placeholder what leaving them alone does.
 *
 * A project other than the parent's needs an account to use there, which is why
 * that field appears with it rather than on its own: a session bound to no
 * account in its project could not be started.
 */
export function SessionFork({
  c,
  connections,
  projects,
  parentProject,
  agent,
  running,
  close,
  fork,
}: {
  c: Connection;
  connections: readonly RoutableConnection[];
  projects: readonly Project[];
  /** The parent's project, which is where a fork goes unless asked otherwise. */
  parentProject: string;
  /** Only accounts for the parent's agent can run its conversation. */
  agent: string;
  /** Only a child beside its parent can be taken of a session that runs. */
  running: boolean;
  close: () => void;
  fork: (target: ForkTarget) => Promise<unknown>;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const id = useId();
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const here =
    connections.find((item) => item.baseUrl === c.baseUrl) ?? connections[0];
  const [handle, setHandle] = useState(here?.handle ?? "");
  const [project, setProject] = useState(parentProject);
  const [account, setAccount] = useState("");
  const [name, setName] = useState("");
  const [alias, setAlias] = useState("");
  useEffect(() => {
    if (!project) setProject(parentProject);
  }, [parentProject, project]);

  // The browser reaches one connection at a time, and an archive cannot be
  // written to another one from here: a Connect client in a browser has no
  // client-streaming call to send it with. The field is still a choice because
  // the gateway will offer more than one; until then, saying so beats a
  // selection that quietly forks in the wrong place.
  const elsewhere = !!here && handle !== here.handle;
  const moved = project !== parentProject;
  // Only a child going somewhere else needs an account named, so that is also
  // the only time the list is worth reading.
  const accounts = useRemote((signal) => listAccounts(c, signal), [c], {
    enabled: moved,
  });
  const usable = (accounts.data ?? []).filter((a) => a.agent === agent);
  const aliasProblem = alias ? validateSessionField("alias", alias) : undefined;
  const unsettled = moved && running;
  const valid =
    !!project &&
    !elsewhere &&
    !unsettled &&
    (!moved || !!account) &&
    !aliasProblem;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!valid || pending.current || !dialog.open) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      await fork({
        project: moved ? project : "",
        account: moved ? account : "",
        name: name.trim(),
        alias: alias.trim(),
      });
      dialog.complete(close);
    } catch (failure) {
      // Already worded for a reader by the caller, which knows what an
      // unconfirmed fork means; the dialog stays open on its typed answers.
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }

  return (
    <Dialog
      className="dialog-outside-scrollbar"
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      aria-busy={busy}
    >
      <form className={styles.form} onSubmit={submit}>
        <DialogHeader>
          <DialogTitle>{t("Fork session")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.body}>
          <ScrollArea scrollbarOffset={-8} scrollbarLabel={t("Where it goes")}>
            <Form
              as="fieldset"
              columns={1}
              disabled={busy}
              aria-label={t("Where it goes")}
            >
              <FormField label={t("Connection")} required>
                <ValueMenu
                  label={t("Connection")}
                  value={handle}
                  disabled={busy || connections.length < 2}
                  options={connections.map((item) => ({
                    value: item.handle,
                    label: item.alias,
                    icon: (
                      <ConnectionIcon
                        c={c}
                        transport={item.entry?.transport}
                        baseUrl={item.baseUrl || c.baseUrl}
                      />
                    ),
                  }))}
                  choose={(value) => {
                    if (value === handle) return;
                    setHandle(value);
                    setError("");
                  }}
                />
              </FormField>
              <FormField label={t("Project")} required>
                <ValueMenu
                  label={t("Project")}
                  searchable
                  value={project}
                  disabled={busy || elsewhere || !projects.length}
                  options={projects.map((p) => ({
                    value: projectId(p),
                    label: p.name || p.alias,
                    searchText: p.alias,
                  }))}
                  choose={(value) => {
                    setProject(value);
                    setAccount("");
                  }}
                />
              </FormField>
              {moved && (
                <FormField label={t("Account")} required>
                  <ValueMenu
                    label={t("Account")}
                    reserveDescriptionSpace
                    alignItemWithTrigger
                    value={account}
                    disabled={busy || elsewhere}
                    options={[
                      { value: "", label: t("Choose an account") },
                      ...usable.map((a) => ({
                        ...accountOption(a),
                        icon: <AgentBrand agent={a.agent} />,
                      })),
                    ]}
                    choose={setAccount}
                  />
                </FormField>
              )}
              <FormField label={t("Title")} htmlFor={`${id}-name`}>
                <input
                  id={`${id}-name`}
                  autoComplete="off"
                  value={name}
                  placeholder={t("Inherited from this conversation when empty")}
                  onChange={(event) => setName(event.target.value)}
                />
              </FormField>
              <FormField label={t("Alias")} htmlFor={`${id}-alias`}>
                <input
                  id={`${id}-alias`}
                  autoComplete="off"
                  value={alias}
                  aria-invalid={!!aliasProblem || undefined}
                  placeholder={t("Assigned automatically when empty")}
                  onChange={(event) => setAlias(event.target.value)}
                />
              </FormField>
              {elsewhere && (
                <ErrorNotice
                  local
                  error={t(
                    "Forking into another connection is not available from the browser yet.",
                  )}
                />
              )}
              {unsettled && (
                <ErrorNotice
                  local
                  error={t(
                    "Stop this session before forking it into another project.",
                  )}
                />
              )}
              {aliasProblem && <ErrorNotice local error={aliasProblem} />}
              {moved && accounts.error && (
                <ErrorNotice error={accounts.error} />
              )}
              {error && <ErrorNotice local error={error} />}
            </Form>
          </ScrollArea>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy || !valid}>
            {t("Fork")}
          </Button>
          <Button type="button" onClick={dialog.dismiss} disabled={busy}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
