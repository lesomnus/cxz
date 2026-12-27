import { useEffect, useState } from "react";
import { useLocalError } from "#src/shared/errors/error-context.tsx";
import { Connection, ref } from "#src/shared/api/connection.ts";
import { projectRef } from "#src/shared/api/project-id.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { UsagePanel } from "./usage-panel";
import { key } from "@lesomnus/payday/store";
import { accountReadPrefix, USAGE_TTL } from "#src/shared/api/read-cache.ts";
import { usageActivityRange } from "./usage-activity-data";

type UsageReportProps = {
  c: Connection;
  session?: string;
  project?: string;
  account?: string;
  accountId?: Uint8Array;
  className?: string;
  refreshVersion?: number;
  hideRefresh?: boolean;
  onLoadingChange?: (loading: boolean) => void;
};

export function UsageReport(props: UsageReportProps) {
  const { c, session = "", project = "", account = "", accountId } = props;
  const identity = accountId?.length ? key(accountId) : account;
  // A refresh keeps this view mounted; a different resource starts a clean view.
  return (
    <UsageReportView
      key={JSON.stringify([c.clientId, session, project, identity])}
      {...props}
    />
  );
}

function UsageReportView({
  c,
  session = "",
  project = "",
  account = "",
  accountId,
  className,
  refreshVersion = 0,
  hideRefresh = false,
  onLoadingChange,
}: UsageReportProps) {
  useLocale();
  const [weeks, setWeeks] = useState<number>();
  const identity = accountId?.length ? key(accountId) : account;
  const cachePrefix = identity
    ? `${accountReadPrefix(identity)}usage/`
    : `usage/${encodeURIComponent(JSON.stringify([session, project]))}/`;
  const request = {
    session: session ? ref(session) : undefined,
    project: !session && project ? projectRef(project) : undefined,
    account: identity
      ? accountId?.length
        ? { key: { case: "id" as const, value: accountId } }
        : { key: { case: "alias" as const, value: account } }
      : undefined,
  };
  const stats = useRemote(
    (signal) =>
      c.sessions.conversationStats(request, { signal, timeoutMs: 20000 }),
    [c, session, project, identity],
    {
      cache: { store: c.reads, key: `${cachePrefix}recent`, ttl: USAGE_TTL },
      refresh: refreshVersion,
    },
  );
  const history = useRemote(
    async (signal) => {
      if (!weeks || !stats.data) return;
      return c.sessions.conversationStats(
        { ...request, ...usageActivityRange(weeks, stats.data.toMs) },
        { signal, timeoutMs: 20000 },
      );
    },
    [c, session, project, identity, weeks, stats.data],
    {
      enabled: !!weeks && !!stats.data && !stats.loading,
      keepPreviousData: true,
      refresh: refreshVersion,
      cache:
        weeks && stats.data
          ? {
              store: c.reads,
              key: `${cachePrefix}history/${weeks}/${stats.data.toMs}`,
              ttl: USAGE_TTL,
            }
          : undefined,
    },
  );
  const readError = useLocalError(stats.error || history.error);
  useEffect(() => {
    onLoadingChange?.(stats.loading || history.loading);
  }, [onLoadingChange, stats.loading, history.loading]);
  return (
    <UsagePanel
      title={t("Conversation usage")}
      stats={stats}
      history={history}
      readError={readError}
      weeks={weeks}
      onWeeksChange={setWeeks}
      refresh={
        hideRefresh
          ? undefined
          : async () => {
              c.reads.invalidatePrefix(cachePrefix);
              await stats.reload();
            }
      }
      refreshVersion={refreshVersion}
      animateActivity={!!identity}
      className={className}
    />
  );
}
