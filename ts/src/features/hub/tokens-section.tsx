import { useCallback, useContext, useEffect, useMemo, useState } from "react";
import {
  ActionMenu,
  Button,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
} from "@lesomnus/nox";
import { HubSession } from "#src/app/workspace-connections.ts";
import {
  type AccessToken,
  HubError,
  HubTokens,
  tokenExpired,
} from "#src/shared/api/hub.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { DateTime, RelativeTime } from "#src/shared/components/date-time.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import { TokenCreateDialog } from "./token-create-dialog";
import { useHubPoll } from "./use-hub-poll";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import styles from "./hub.module.css";

/** Only when a token was last used changes by itself, a minute at a time. */
const POLL_MS = 30_000;

/** What lets a person's own programs use the hub as them. */
export function TokensSection({
  hold,
}: {
  /** Keeps this mounted while a dialog tells something it will not tell again. */
  hold?: (held: boolean) => void;
}) {
  const session = useContext(HubSession);
  const origin = location.origin;
  const api = useMemo(() => new HubTokens(origin), [origin]);
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<AccessToken>();
  const [revokeError, setRevokeError] = useState("");
  const failed = (error: unknown) => {
    if (error instanceof HubError && error.status === 401) session?.signedOut();
  };
  const ask = useCallback((signal: AbortSignal) => api.list(signal), [api]);
  const { value: tokens, error, reload } = useHubPoll(ask, POLL_MS, failed);

  useEffect(() => {
    if (!creating) return;
    hold?.(true);
    return () => hold?.(false);
  }, [creating, hold]);

  const element = useReservedHeight<HTMLElement>(
    "hub-tokens",
    loadState(!!tokens, error),
  );
  if (tokens === null) return null;
  return (
    <section
      ref={element}
      className={styles.section}
      aria-labelledby="hub-tokens-title"
    >
      <header className={styles.heading}>
        <div>
          <h2 id="hub-tokens-title">{t("Access tokens")}</h2>
          <p>
            {t(
              "Approve a roster app key to let a program use selected methods on your nodes.",
            )}
          </p>
        </div>
        <Button
          type="button"
          disabled={!tokens}
          onClick={() => setCreating(true)}
        >
          {t("New token")}
        </Button>
      </header>
      {error && <ErrorNotice error={error} local />}
      {!tokens ? (
        <small className={styles.empty} role="status">
          {t("Loading…")}
        </small>
      ) : !tokens.length ? (
        <small className={styles.empty}>{t("No access tokens yet.")}</small>
      ) : (
        <TableSection>
          <Table
            className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
            aria-label={t("Access tokens")}
            stickyHeader={false}
          >
            <colgroup>
              <col />
              <col className={styles.dateColumn} />
              <col className={styles.dateColumn} />
              <col className={styles.actionsColumn} />
            </colgroup>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Name")}</TableHead>
                <TableHead>{t("Last used")}</TableHead>
                <TableHead>{t("Expires")}</TableHead>
                <TableHead aria-label={t("Actions")} />
              </TableRow>
            </TableHeader>
            <TableBody>
              {tokens.map((token) => (
                <TableRow key={token.id}>
                  <TableHead scope="row">
                    <div className={resourceTableStyles.identity}>
                      <span
                        className={resourceTableStyles.identityTitle}
                        title={token.name}
                      >
                        {token.name}
                      </span>
                      <span className={resourceTableStyles.identityDetail}>
                        {t("Created")}{" "}
                        <RelativeTime value={Date.parse(token.date_created)} />
                      </span>
                      <span
                        className={resourceTableStyles.identityDetail}
                        title={token.scope}
                      >
                        {token.scope || t("All my nodes")}
                      </span>
                      {token.allow?.length ? (
                        <details className={styles.detail}>
                          <summary>{t("Allowed methods")}</summary>
                          {token.allow.map((method) => (
                            <div key={method}>{method}</div>
                          ))}
                        </details>
                      ) : null}
                    </div>
                  </TableHead>
                  <TableCell>
                    {token.date_last_used ? (
                      <RelativeTime value={Date.parse(token.date_last_used)} />
                    ) : (
                      "—"
                    )}
                  </TableCell>
                  <TableCell>
                    {tokenExpired(token) ? (
                      t("expired")
                    ) : token.date_expires ? (
                      <DateTime value={Date.parse(token.date_expires)} />
                    ) : (
                      t("Never")
                    )}
                  </TableCell>
                  <TableCell className={resourceTableStyles.rowActionCell}>
                    <ActionMenu
                      label={t("Controls for {name}", { name: token.name })}
                      triggerClassName={resourceTableStyles.rowActionTrigger}
                      motion={{ from: "top-right", effect: "reveal" }}
                      items={[
                        {
                          label: t("Revoke"),
                          icon: <Icon name="remove" aria-hidden="true" />,
                          danger: true,
                          run: () => {
                            setRevokeError("");
                            setRevoking(token);
                          },
                        },
                      ]}
                    />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </TableSection>
      )}
      {creating && (
        <TokenCreateDialog
          api={api}
          origin={origin}
          created={reload}
          failed={failed}
          close={() => setCreating(false)}
        />
      )}
      {revoking && (
        <ConfirmationDialog
          title={t("Revoke access token")}
          confirmLabel={t("Revoke")}
          failureMessage={revokeError || undefined}
          execute={async () => {
            try {
              await api.revoke(revoking.id);
            } catch (error) {
              // Revoked from another page, which is what was asked for.
              if (!(error instanceof HubError && error.status === 404)) {
                setRevokeError(
                  error instanceof Error ? error.message : String(error),
                );
                failed(error);
                return false;
              }
            }
            reload();
            return true;
          }}
          close={() => setRevoking(undefined)}
        >
          {t(
            "Revoke {name}? Whatever uses it is cut off now and needs a new token.",
            { name: revoking.name },
          )}
        </ConfirmationDialog>
      )}
    </section>
  );
}
