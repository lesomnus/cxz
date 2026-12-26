import { Button } from "@lesomnus/nox";
import { useRef, useState } from "react";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import styles from "./conversation-loading.module.css";

/**
 * In place of a conversation that is kept where nothing runs to read it: the
 * project was idle and is asleep. Reading does not wake it, so it asks.
 */
export function ConversationAsleep({ wake }: { wake: () => Promise<unknown> }) {
  useLocale();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const lock = useRef(false);
  async function start() {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    try {
      await wake();
    } catch (e) {
      setError(String(e));
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }
  return (
    <div className={styles.overlay}>
      <div className={styles.status} role="status" aria-live="polite">
        <strong>{t("This session's project is asleep.")}</strong>
        <span>
          {t(
            "It was idle, so it was put to sleep. The conversation is kept and is shown once the project runs again.",
          )}
        </span>
        <Button
          className={styles.wake}
          variant="outline"
          loading={busy}
          disabled={busy}
          onClick={() => void start()}
        >
          {busy ? t("Waking…") : t("Wake project")}
        </Button>
        {error && (
          <ErrorNotice
            local
            as="small"
            className={styles.error}
            error={error}
          />
        )}
      </div>
    </div>
  );
}
