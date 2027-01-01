import { useEffect } from "react";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import type { Session } from "#gen/cxz/session_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { accountQuotaKey, USAGE_TTL } from "#src/shared/api/read-cache.ts";
import { readAccountQuota } from "./account-quota";

/** Account cards and account selectors share the same bounded metadata read. */
export function useAccountQuota({
  c,
  agent,
  sessions,
  identity,
  refreshVersion = 0,
}: {
  c: Connection;
  agent: string;
  sessions: Session[];
  identity: string;
  refreshVersion?: number;
}) {
  // A session that left the account and came back is read anew.
  const sources = sessions.map((session) =>
    session.dateAccountBound
      ? `${session.runtimeId}@${timestampMs(session.dateAccountBound)}`
      : session.runtimeId,
  );
  const identities = JSON.stringify(sources.sort());
  const quota = useRemote(
    (signal) => readAccountQuota(c, agent, sessions, signal),
    [c, identity, agent, identities],
    {
      cache: {
        store: c.reads,
        key: accountQuotaKey(identity, agent, sources),
        ttl: USAGE_TTL,
      },
      refresh: refreshVersion,
    },
  );
  useEffect(() => {
    const refresh = () => {
      if (document.visibilityState === "visible") quota.revalidate();
    };
    const timer = setInterval(refresh, 60000);
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      clearInterval(timer);
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [c, identity, agent, identities]);
  return quota;
}
