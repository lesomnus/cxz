import { type FormEvent, useEffect, useId, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
} from "@lesomnus/nox";
import {
  connectionName,
  type HubNode,
  type HubNodes,
  joinCommands,
  type JoinToken,
} from "#src/shared/api/hub.ts";
import { CopyButton } from "#src/shared/components/copy-button.tsx";
import { DateTime } from "#src/shared/components/date-time.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./hub.module.css";

/**
 * Adds a node, or gives one it already has a new join token, and then waits for
 * the machine to use it.
 */
export function NodeJoinDialog({
  api,
  origin,
  node,
  nodes,
  issued,
  open,
  failed,
  close,
}: {
  api: HubNodes;
  origin: string;
  /** The node to join again; absent to add one. */
  node?: HubNode;
  nodes: readonly HubNode[];
  /** A token exists now, and it is told only here. */
  issued: () => void;
  open: (node: HubNode) => void;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const id = useId();
  const dialog = useDialogClose(close);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [joining, setJoining] = useState<{ node: HubNode } & JoinToken>();
  // Joining is what sets the date, so an attachment made with the credential
  // that is being replaced is not taken for the new one.
  const current = nodes.find((item) => item.id === joining?.node.id);
  const attached =
    !!joining &&
    current?.state === "attached" &&
    current.date_joined !== joining.node.date_joined;
  const expired = useExpired(joining?.expires) && !attached;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!node && !connectionName.test(name)) {
      setError(
        t(
          "Use 1–40 lowercase letters, digits or hyphens, starting with a letter or digit.",
        ),
      );
      return;
    }
    setBusy(true);
    setError("");
    try {
      if (node) {
        const token = await api.joinToken(node.id);
        setJoining({ node, ...token });
      } else {
        const { join_token, expires, ...created } = await api.create(name);
        setJoining({ node: created, join_token, expires });
      }
      issued();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
      failed(error);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      // The token is not told again, so a stray click must not lose it.
      dismissible={!busy && (!joining || attached || expired)}
      aria-busy={busy}
    >
      {!joining ? (
        <form onSubmit={submit} noValidate>
          <DialogHeader>
            <DialogTitle>
              {node ? t("New join token") : t("Add node")}
            </DialogTitle>
          </DialogHeader>
          <DialogBody className={styles.dialog}>
            {node ? (
              <p>
                {t(
                  "{name} stays connected until the new token is used on the machine. Then the connection it has now ends, and a new one takes its place.",
                  { name: node.name },
                )}
              </p>
            ) : (
              <Form as="fieldset" columns={1} aria-label={t("Add node")}>
                <FormField label={t("Name")} htmlFor={`${id}-name`}>
                  <input
                    id={`${id}-name`}
                    value={name}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    maxLength={40}
                    placeholder="my-machine"
                    aria-describedby={`${id}-rule`}
                    aria-invalid={!!error || undefined}
                    autoFocus
                    onChange={(event) => {
                      setName(event.target.value);
                      setError("");
                    }}
                  />
                </FormField>
                <small id={`${id}-rule`} className={styles.hint}>
                  {t(
                    "Lowercase letters, digits and hyphens. It cannot be changed later.",
                  )}
                </small>
              </Form>
            )}
            {error && <ErrorNotice error={error} local />}
          </DialogBody>
          <DialogFooter>
            <Button type="submit" loading={busy} disabled={busy}>
              {node ? t("Make token") : t("Add node")}
            </Button>
            <Button type="button" onClick={dialog.dismiss} disabled={busy}>
              {t("Cancel")}
            </Button>
          </DialogFooter>
        </form>
      ) : (
        <>
          <DialogHeader>
            <DialogTitle>
              {t("Join {name}", { name: joining.node.name })}
            </DialogTitle>
          </DialogHeader>
          <DialogBody className={styles.dialog}>
            {!attached && (
              <>
                <p>{t("Run these on the machine, one after the other:")}</p>
                <ol className={styles.commands}>
                  {joinCommands(joining.join_token, origin).map((command) => (
                    <li key={command} className={styles.command}>
                      <code>{command}</code>
                      <CopyButton value={command} />
                    </li>
                  ))}
                </ol>
                <p className={styles.hint}>
                  {t(
                    "The token is shown once, here. It works one time, until:",
                  )}{" "}
                  <DateTime value={Date.parse(joining.expires)} />
                </p>
              </>
            )}
            <p role="status">
              {attached
                ? t("{name} is attached.", { name: joining.node.name })
                : expired
                  ? t(
                      "The token has expired. Close this and make a new join token.",
                    )
                  : t("Waiting for {name} to attach…", {
                      name: joining.node.name,
                    })}
            </p>
          </DialogBody>
          <DialogFooter>
            {attached && (
              <Button
                type="button"
                onClick={() => dialog.complete(() => open(joining.node))}
              >
                {t("Open")}
              </Button>
            )}
            <Button type="button" onClick={dialog.dismiss}>
              {t("Close")}
            </Button>
          </DialogFooter>
        </>
      )}
    </Dialog>
  );
}

function useExpired(expires?: string) {
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    if (!expires) return;
    const timer = setTimeout(
      () => setExpired(true),
      Math.max(0, Date.parse(expires) - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [expires]);
  return expired;
}
