import { useEffect } from "react";
import { key } from "@lesomnus/payday/store";
import type { Account } from "#gen/cxz/account_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { ACCOUNT_INFO_TTL } from "#src/shared/api/read-cache.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { accountRef } from "./account-data";

/** What an account's provider offers, and when it was asked. */
export function useAccountModels(
  c: Pick<Connection, "accounts" | "reads">,
  account?: Account,
) {
  const cacheKey = `account-models/${key(account?.id)}/${account?.alias ?? ""}`;
  const catalog = useRemote(
    async (signal) => {
      const { models, needsLogin } = await c.accounts.models(
        accountRef(account!.alias),
        { signal, timeoutMs: 20000 },
      );
      return { models, needsLogin, readAt: new Date() };
    },
    [c, account?.alias],
    {
      enabled: !!account,
      cache: { store: c.reads, key: cacheKey, ttl: ACCOUNT_INFO_TTL },
    },
  );
  const needsLogin = !!account && !!catalog.data?.needsLogin;
  // A login elsewhere answers this; do not keep asking for one it already has.
  useEffect(() => {
    if (needsLogin) c.reads.invalidate(cacheKey);
  }, [c, cacheKey, needsLogin]);
  return { ...catalog, needsLogin };
}
