import { errorInfos } from "#src/shared/api/error-info.ts";
import { t } from "#src/shared/i18n/i18n.ts";

// Match the runtime's missing-profile challenge to the session being started.
export function requiredSessionLogin(
  error: unknown,
  account: string,
  creationKey: string,
) {
  for (const { reason, domain, metadata } of errorInfos(error)) {
    const key = metadata.session_key || creationKey;
    if (
      reason === "PROJECT_LOGIN_REQUIRED" &&
      domain === "cxz.auth" &&
      metadata.account &&
      metadata.account === account &&
      key === creationKey
    )
      return { account: metadata.account, key };
  }
}

// The account whose one shared login is missing. A login made for the session
// would not help, and starting the shared one takes over a login somebody else
// may have under way, so it is left to the person, on the account's page.
export function requiredCentralLogin(error: unknown) {
  return errorInfos(error).find(
    ({ reason, domain, metadata }) =>
      reason === "CENTRAL_LOGIN_REQUIRED" &&
      domain === "cxz.auth" &&
      metadata.account,
  )?.metadata.account;
}

export function centralLoginMessage(account: string) {
  return t(
    "Account {account} is not logged in. Log in on its account page (for Claude, with a token that claude setup-token makes), then start the session again.",
    { account },
  );
}
