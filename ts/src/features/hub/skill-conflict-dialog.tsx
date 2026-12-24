import { useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import type {
  HubSkill,
  HubSkillStatus,
  SkillHost,
} from "#src/shared/api/hub-skills.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./hub.module.css";

/** Whose version of a skill stays at a node that has one of its own. */
export function SkillConflictDialog({
  skill,
  host,
  status,
  resolve,
  failed,
  close,
}: {
  skill: HubSkill;
  host: SkillHost;
  status: HubSkillStatus;
  resolve: (use: "hub" | "node") => Promise<void>;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const [busy, setBusy] = useState<"hub" | "node">();
  const [error, setError] = useState("");
  const names = { name: skill.name, node: host.name };
  async function decide(use: "hub" | "node") {
    if (busy) return;
    setBusy(use);
    setError("");
    try {
      await resolve(use);
      dialog.dismiss();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
      failed(error);
    } finally {
      setBusy(undefined);
    }
  }
  const choice = (use: "hub" | "node", label: string) => (
    <Button
      type="button"
      loading={busy === use}
      disabled={!!busy}
      onClick={() => void decide(use)}
    >
      {label}
    </Button>
  );
  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      aria-busy={!!busy}
    >
      <DialogHeader>
        <DialogTitle>{t("{name} on {node}", names)}</DialogTitle>
      </DialogHeader>
      <DialogBody className={styles.dialog}>
        <p>
          {status === "kept"
            ? t(
                "{node} keeps its own version of {name}, and the hub leaves it alone.",
                names,
              )
            : skill.erased
              ? t(
                  "{name} was removed from the hub, but it was changed on {node}, so it is still there.",
                  names,
                )
              : t(
                  "{node} has a version of {name} that did not come from the hub, so it was not replaced.",
                  names,
                )}
        </p>
        <p className={styles.hint}>
          {skill.erased
            ? t("Deleting it there cannot be undone.")
            : t(
                "Using the hub's version replaces the one on the node, which cannot be undone.",
              )}
        </p>
        {error && <ErrorNotice error={error} local />}
      </DialogBody>
      <DialogFooter>
        {status !== "kept" && choice("node", t("Keep the node's"))}
        {choice(
          "hub",
          skill.erased ? t("Delete it there") : t("Use the hub's version"),
        )}
        <Button type="button" onClick={dialog.dismiss} disabled={!!busy}>
          {t("Cancel")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
