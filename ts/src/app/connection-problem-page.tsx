import { useState } from "react";
import { Button } from "@lesomnus/nox";
import {
  connectionProblemMessage,
  type ConnectionProblem,
} from "#src/shared/api/connection-state.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";

/** In place of the workspace while its connection cannot be used. */
export function ConnectionProblemPage({
  handle,
  problem,
  manage = false,
  retry,
}: {
  handle?: string;
  problem: ConnectionProblem;
  /** The person may have to do something about a node of theirs. */
  manage?: boolean;
  retry: () => Promise<void> | undefined;
}) {
  useLocale();
  const [busy, setBusy] = useState(false);
  return (
    <main className="empty route-not-found">
      {problem === "detached" ? (
        // A state this connection is in, not an error: nothing to act on, and
        // the page moves on by itself.
        <div role="status">
          <h1>{t("Waiting for this connection")}</h1>
          <p>
            {connectionProblemMessage(problem)}{" "}
            {t("It reconnects on its own; waiting…")}
          </p>
        </div>
      ) : problem === "unreachable" ? (
        <>
          <h1>{t("Connection unreachable")}</h1>
          <p role="alert">{connectionProblemMessage(problem)}</p>
        </>
      ) : (
        <h1>{connectionProblemMessage(problem)}</h1>
      )}
      <small>{handle}</small>
      {problem === "unreachable" && (
        <p>
          <Button
            type="button"
            loading={busy}
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              try {
                await retry();
              } finally {
                setBusy(false);
              }
            }}
          >
            {t("Retry")}
          </Button>
        </p>
      )}
      <RouteLink to="/session" search={{}}>
        {t("Back to sessions")}
      </RouteLink>
      {manage && (
        <RouteLink to="/setting/connection" search={{}}>
          {t("Manage nodes")}
        </RouteLink>
      )}
      <RouteLink to="/log">{t("Logs")}</RouteLink>
    </main>
  );
}
