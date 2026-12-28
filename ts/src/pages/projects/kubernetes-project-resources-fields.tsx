import { Code, ConnectError } from "@connectrpc/connect";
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
  SegmentedControl,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@lesomnus/nox";
import type { Project } from "#gen/cxz/project_pb";
import {
  ProjectResourcesState,
  type ProjectResources,
} from "#gen/cxz/project_svc_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { kubernetesResourceFields } from "./kubernetes-project-fields";
import {
  resourceChange,
  resourceDraft,
  resourceRows,
  resourceSource,
  resourceStateLabel,
  type ResourceList,
} from "./kubernetes-project-resources";
import styles from "./project-configuration.module.css";

const message = (error: unknown) => ConnectError.from(error).rawMessage;
const ref = (project: Project) => ({
  key: { case: "id" as const, value: project.id },
});

/** The CPU and memory of a project's pods, and the way to change them. */
export function KubernetesProjectResources({
  c,
  project,
}: {
  c: Connection;
  project: Project;
}) {
  const [open, setOpen] = useState(false);
  const [saved, setSaved] = useState<ProjectResources>();
  const status = project.status;
  const read = useRemote(
    async (signal) => {
      try {
        const now = await c.projects.resources(
          { ref: ref(project) },
          { signal, timeoutMs: 15_000, ...errorNotificationOptions(false) },
        );
        setSaved(undefined);
        return now;
      } catch (error) {
        // A manager from before it could be asked.
        if (ConnectError.from(error).code === Code.Unimplemented) return;
        throw error;
      }
    },
    // A pod that was made, or is gone, may have other values.
    [
      c,
      projectId(project),
      status?.containerState,
      status?.provisionStep,
      status?.provisionAttempt,
      status?.runtimeOutdated,
    ],
  );
  const data = saved ?? read.data;
  return (
    <div className={styles.resources}>
      <span className={styles.note}>
        {data
          ? t(
              "Set when a Kubernetes project is added. Only its CPU and memory can be changed.",
            )
          : t("Set when a Kubernetes project is added.")}
      </span>
      {!data && read.loading && <span role="status">{t("Loading…")}</span>}
      {read.error && (
        <>
          <ErrorNotice error={read.error} local />
          <Button type="button" onClick={() => void read.reload()}>
            {t("Retry")}
          </Button>
        </>
      )}
      {data && (
        <>
          <ResourceTable data={data} />
          <p role="status" data-state={ProjectResourcesState[data.state]}>
            {resourceStateLabel(data.state)}
          </p>
          {data.problem && <ErrorNotice error={data.problem} local />}
          <Button type="button" onClick={() => setOpen(true)}>
            {t("Change CPU and memory")}
          </Button>
        </>
      )}
      {open && data && (
        <ChangeResources
          c={c}
          project={project}
          data={data}
          changed={(now) => {
            setSaved(now);
            setOpen(false);
          }}
          close={() => setOpen(false)}
        />
      )}
    </div>
  );
}

const listLabel = (list: ResourceList, name: string) => {
  const field = kubernetesResourceFields.find(
    ({ path }) => path[0] === list && path[1] === name,
  );
  if (field) return t(field.label);
  return `${list === "requests" ? t("Requests") : t("Limits")} · ${name}`;
};

function ResourceTable({ data }: { data: ProjectResources }) {
  return (
    <div className={styles.resourceTable}>
      <Table aria-label={t("CPU and memory")} stickyHeader={false}>
        <TableHeader>
          <TableRow>
            <TableHead>{t("Resource")}</TableHead>
            <TableHead>{t("Project")}</TableHead>
            <TableHead>{t("Installation")}</TableHead>
            <TableHead>{t("Next pod")}</TableHead>
            <TableHead>{t("Pod now")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {resourceRows(data).map((row) => {
            const source = resourceSource(row.next);
            return (
              <TableRow key={`${row.list}.${row.name}`}>
                <TableHead scope="row">
                  {listLabel(row.list, row.name)}
                </TableHead>
                <TableCell>
                  {data[row.list]?.inherited ? (
                    <span className={styles.note}>{t("Inherited")}</span>
                  ) : (
                    (row.project ?? "—")
                  )}
                </TableCell>
                <TableCell>{row.installation ?? "—"}</TableCell>
                <TableCell>
                  {row.next?.value || "—"}
                  {source && (
                    <small className={styles.source}>
                      {t("from {source}", { source })}
                    </small>
                  )}
                </TableCell>
                <TableCell>
                  {row.running ?? "—"}
                  {row.clusterSet && (
                    <small className={styles.source}>
                      {t("from {source}", { source: "LimitRange" })}
                    </small>
                  )}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}

function ChangeResources({
  c,
  project,
  data,
  changed,
  close,
}: {
  c: Connection;
  project: Project;
  data: ProjectResources;
  changed: (data: ProjectResources) => void;
  close: () => void;
}) {
  const dialog = useDialogClose(close);
  const id = useId();
  const cancel = useRef<HTMLButtonElement>(null);
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => request.current?.abort(), []);
  // What was read when the dialog opened is what a person changes, also when
  // it is read again underneath.
  const [before] = useState(data);
  const [draft, setDraft] = useState(() => ({
    requests: resourceDraft(before.requests),
    limits: resourceDraft(before.limits),
  }));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const requests = resourceChange(before.requests, draft.requests);
  const limits = resourceChange(before.limits, draft.limits);

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (request.current || (!requests && !limits)) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError("");
    try {
      const now = await c.projects.setResources(
        {
          ref: ref(project),
          clientId: crypto.randomUUID(),
          requests,
          limits,
        },
        {
          signal: controller.signal,
          timeoutMs: 30_000,
          ...errorNotificationOptions(false),
        },
      );
      if (controller.signal.aborted) return;
      dialog.complete(() => changed(now));
    } catch (failure) {
      if (!controller.signal.aborted) setError(message(failure));
    } finally {
      request.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      initialFocus={cancel}
      aria-busy={busy}
      className="confirmation-dialog"
    >
      <form onSubmit={save}>
        <DialogHeader>
          <DialogTitle>{t("Change CPU and memory")}</DialogTitle>
        </DialogHeader>
        <DialogBody>
          {(["requests", "limits"] as const).map((list) => {
            const label = list === "requests" ? t("Requests") : t("Limits");
            const { own } = draft[list];
            return (
              <Form
                key={list}
                as="fieldset"
                columns={2}
                disabled={busy}
                aria-label={label}
              >
                <FormField label={label} fullWidth>
                  <SegmentedControl
                    label={label}
                    value={own ? "own" : "inherit"}
                    onChange={(value) =>
                      setDraft((old) => ({
                        ...old,
                        [list]:
                          value === "own"
                            ? { ...old[list], own: true }
                            : {
                                own: false,
                                cpu: before[list]?.installation.cpu ?? "",
                                memory: before[list]?.installation.memory ?? "",
                              },
                      }))
                    }
                    options={[
                      { value: "inherit", label: t("The installation's") },
                      { value: "own", label: t("The project's own") },
                    ]}
                    disabled={busy}
                  />
                </FormField>
                {kubernetesResourceFields
                  .filter(({ path }) => path[0] === list)
                  .map(({ label, path: [, name], placeholder }) => (
                    <FormField
                      key={name}
                      label={t(label)}
                      htmlFor={`${id}-${list}-${name}`}
                    >
                      <input
                        id={`${id}-${list}-${name}`}
                        autoComplete="off"
                        spellCheck={false}
                        disabled={busy || !own}
                        value={draft[list][name]}
                        placeholder={own ? placeholder : undefined}
                        onChange={(event) => {
                          const { value } = event.target;
                          setDraft((old) => ({
                            ...old,
                            [list]: { ...old[list], [name]: value },
                          }));
                        }}
                      />
                    </FormField>
                  ))}
              </Form>
            );
          })}
          <p className={styles.note}>
            {t(
              "Values of the project's own replace both of the installation's: one left empty is not set. The pod that runs now is not changed; the next one gets these values.",
            )}
          </p>
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button
            type="submit"
            loading={busy}
            disabled={busy || (!requests && !limits)}
          >
            {t("Save")}
          </Button>
          <Button
            ref={cancel}
            type="button"
            disabled={busy}
            onClick={dialog.dismiss}
          >
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
