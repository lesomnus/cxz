import { type FormEvent, useEffect, useState } from "react";
import { Button, ButtonAnchor } from "@lesomnus/nox";
import { authenticate } from "#src/shared/api/connection.ts";
import {
  providerSignIn,
  signInMethods,
  type SignInMethods,
} from "#src/shared/api/hub.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";
import styles from "./sign-in.module.css";

export function SignIn({
  origin,
  ended,
  handle,
  page,
  signedIn,
}: {
  origin: string;
  /** The page was open and lost its session, rather than opened without one. */
  ended: boolean;
  handle?: string;
  /** The address to come back to from the provider. */
  page: string;
  signedIn: () => Promise<void>;
}) {
  useLocale();
  const [methods, setMethods] = useState<SignInMethods | null>();
  const [attempt, retry] = useState(0);
  const [byToken, setByToken] = useState(false);
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    setMethods(undefined);
    signInMethods(origin, controller.signal).then(
      (result) => {
        if (!controller.signal.aborted) setMethods(result);
      },
      () => {
        if (!controller.signal.aborted) setMethods(null);
      },
    );
    return () => controller.abort();
  }, [origin, attempt]);

  async function login(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await authenticate(token, origin);
      setToken("");
      setError("");
      await signedIn();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="login">
      <h1>cxz</h1>
      <p>{t("Your projects, wherever you are.")}</p>
      {ended && (
        <p role="status">
          {t(
            "Your session has ended. Sign in to go on where you were. Message drafts in this tab are kept.",
          )}{" "}
          {methods?.oidc &&
            t(
              "If the hub refuses you, its administrator no longer admits this account.",
            )}
        </p>
      )}
      {methods === undefined && <p role="status">{t("Loading…")}</p>}
      {methods === null && (
        <>
          <p role="alert">{t("Could not load sign-in methods.")}</p>
          <Button type="button" onClick={() => retry((n) => n + 1)}>
            {t("Retry")}
          </Button>
        </>
      )}
      {methods?.oidc && (
        <ButtonAnchor
          className={styles.provider}
          href={providerSignIn(origin, page)}
        >
          {t("Sign in with SSO")}
        </ButtonAnchor>
      )}
      {methods?.oidc && methods.token && !byToken && (
        <Button
          type="button"
          className={styles.other}
          onClick={() => setByToken(true)}
        >
          {t("Use the administrator token")}
        </Button>
      )}
      {methods?.token && (byToken || !methods.oidc) && (
        <form onSubmit={login}>
          <label>
            {methods.oidc ? t("Administrator token") : t("Web access token")}
            <input
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              autoComplete="current-password"
              autoFocus={byToken}
              required
            />
          </label>
          <Button disabled={busy}>{t("Connect")}</Button>
        </form>
      )}
      {error && <p role="alert">{error}</p>}
      <small>{handle}</small>
      <RouteLink to="/log">{t("Logs")}</RouteLink>
    </main>
  );
}
