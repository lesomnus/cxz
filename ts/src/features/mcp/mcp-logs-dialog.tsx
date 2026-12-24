import { useEffect, useState } from "react";
import { ConnectError } from "@connectrpc/connect";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./mcp.module.css";

/** What a session's own process of the server wrote to its stderr. */
export function McpLogsDialog({
  c,
  session,
  title,
  id,
  name,
  close,
}: {
  c: Connection;
  /** Its runtime id, which is what a connection list has. */
  session: string;
  title: string;
  id: string;
  name: string;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const [text, setText] = useState<string>();
  const [error, setError] = useState("");
  const [reading, setReading] = useState(true);
  const [turn, setTurn] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setReading(true);
    setError("");
    c.sessions
      .mcpLogs(
        { ref: { key: { case: "runtimeId", value: session } }, id },
        { signal, ...errorNotificationOptions(false) },
      )
      .then(
        (reply) => {
          if (signal.aborted) return;
          setText(reply.text);
          setReading(false);
        },
        (error) => {
          if (signal.aborted) return;
          setError(ConnectError.from(error).rawMessage);
          setReading(false);
        },
      );
    return () => controller.abort();
  }, [c, session, id, turn]);

  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      aria-busy={reading}
    >
      <DialogHeader>
        <DialogTitle>{t("Log of {name}", { name })}</DialogTitle>
      </DialogHeader>
      <DialogBody className={styles.dialog}>
        <p className={styles.hint}>
          {t(
            "What it wrote to stderr for {session}, up to 1 MiB since it last connected. Values of its environment are masked.",
            { session: title || session },
          )}
        </p>
        {error && <ErrorNotice error={error} local />}
        {text === undefined ? (
          reading && <small role="status">{t("Loading…")}</small>
        ) : text ? (
          <pre className={styles.log} tabIndex={0} aria-label={t("Log")}>
            {text}
          </pre>
        ) : (
          <small role="status">{t("It wrote nothing.")}</small>
        )}
      </DialogBody>
      <DialogFooter>
        <Button
          type="button"
          loading={reading}
          disabled={reading}
          onClick={() => setTurn((turn) => turn + 1)}
        >
          {t("Refresh")}
        </Button>
        <Button type="button" onClick={dialog.dismiss}>
          {t("Close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
