import { useMemo } from "react";
import type { SessionEvent } from "#gen/cxz/session_pb";
import { approvalSummary } from "#src/features/session/model/journal.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./approval-summary.module.css";

/** What the toolbar's Allow and Deny decide next, without opening its card. */
export function ApprovalSummary({
  requests,
}: {
  requests: readonly SessionEvent[];
}) {
  const locale = useLocale();
  const active = requests[0];
  const summary = useMemo(
    () => active && approvalSummary(active),
    [active, locale],
  );
  if (!summary) return null;
  const { title, text } = summary;
  const more = requests.length - 1;
  return (
    <div
      className={styles.summary}
      role="status"
      aria-label={t("Waiting for approval")}
      data-approval-summary
      data-request-id={active.requestId}
    >
      <strong>{title}</strong>
      <code dir="ltr">{text}</code>
      {more > 0 && <small>{t("{count} more", { count: more })}</small>}
    </div>
  );
}
