import { type FormEvent, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
} from "@lesomnus/nox";
import type { HubNode } from "#src/shared/api/hub.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { NodeNameField, nodeNameProblem } from "./node-name-field";
import styles from "./hub.module.css";

/** Calls a node something else. Its machine stays attached and is told nothing. */
export function NodeRenameDialog({
  node,
  rename,
  failed,
  close,
}: {
  node: HubNode;
  rename: (name: string) => Promise<void>;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const [name, setName] = useState(node.name);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    const problem = nodeNameProblem(name);
    setError(problem);
    if (problem) return;
    setBusy(true);
    try {
      await rename(name);
      dialog.dismiss();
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
      dismissible={!busy}
      aria-busy={busy}
    >
      <form onSubmit={submit} noValidate>
        <DialogHeader>
          <DialogTitle>{t("Rename node")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <p>
            {t(
              "{name} stays attached. Addresses that use its old name stop working.",
              { name: node.name },
            )}
          </p>
          <Form as="fieldset" columns={1} aria-label={t("Rename node")}>
            <NodeNameField
              value={name}
              invalid={!!error}
              change={(name) => {
                setName(name);
                setError("");
              }}
            />
          </Form>
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button
            type="submit"
            loading={busy}
            disabled={busy || name === node.name}
          >
            {t("Rename")}
          </Button>
          <Button type="button" onClick={dialog.dismiss} disabled={busy}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
