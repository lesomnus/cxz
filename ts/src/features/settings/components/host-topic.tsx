import { type ReactNode, useEffect, useState } from "react";
import { Button, Section } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { type HostAccess, readHost } from "#src/shared/api/host.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { loadState, useReservedHeight } from "../use-reserved-height";
import { HostCommands } from "./host-commands";
import styles from "./installation-settings.module.css";

/** A change that was made, and what is left of it. */
export type HostWarning = { warning: string };

export type HostActions = {
  /** Whether this gateway changes its host; no control is shown without it. */
  changes: boolean;
  busy: boolean;
  /** Why the last change was not made, for a dialog that covers the topic. */
  error: string;
  /**
   * Makes a change, and reads the topic again whatever came of it. What it
   * returns is told to the person, a warning as something still to be done. It
   * reports whether the change was made.
   */
  act: (change: () => Promise<string | HostWarning>) => Promise<boolean>;
};

/**
 * One topic of the host's settings. Without a host that answers there is
 * nothing to show: the section on changes from the web says why.
 */
export function HostTopic<T>({
  c,
  access,
  topic,
  title,
  commands,
  children,
}: {
  c: Connection;
  access?: HostAccess;
  topic: string;
  title: string;
  /** What to run on the host instead, while changes are off. */
  commands: readonly (readonly [command: string, description: string])[];
  children: (data: T, actions: HostActions) => ReactNode;
}) {
  const ready = access?.host === "ready";
  const known = ready && access.topics.includes(topic);
  const data = useRemote(
    (signal) => readHost<T>(c, topic, signal),
    [c, topic],
    { enabled: known },
  );
  // What was read last stays, and with it an open dialog and what is typed in it,
  // while a later read fails.
  const [last, setLast] = useState<{ c: Connection; data: T }>();
  useEffect(() => {
    if (data.data !== undefined) setLast({ c, data: data.data });
  }, [c, data.data]);
  const shown = data.data ?? (last?.c === c ? last.data : undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState("");
  async function act(change: () => Promise<string | HostWarning>) {
    setBusy(true);
    setError("");
    setResult("");
    try {
      const told = await change();
      if (typeof told === "string") setResult(told);
      else setError(told.warning);
      return true;
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
      return false;
    } finally {
      setBusy(false);
      // A change that failed may have been made in part.
      void data.reload();
    }
  }
  const fixed = !!access?.fixed?.includes(topic);
  const changes = !!access?.changes && !fixed;
  const element = useReservedHeight<HTMLElement>(
    `host-${topic} ${c.baseUrl}`,
    ready ? loadState(!known || shown !== undefined, data.error) : "failed",
    // About what the shortest topic takes.
    150,
  );
  if (!ready) return null;
  return (
    <Section
      ref={element}
      className={styles.section}
      aria-label={title}
      aria-busy={busy || data.loading}
    >
      <h2>{title}</h2>
      {!known ? (
        <p>
          {t(
            "The helper on the host is older than this page. Update cxz there and start it again.",
          )}
        </p>
      ) : (
        <>
          {data.error && (
            <>
              <ErrorNotice error={data.error} local />
              <div className={styles.actions}>
                <Button onClick={() => void data.reload()}>{t("Retry")}</Button>
              </div>
            </>
          )}
          {shown !== undefined
            ? children(shown, { changes, busy, error, act })
            : !data.error && <p>{t("Loading…")}</p>}
        </>
      )}
      {error && <ErrorNotice error={error} local />}
      <p role="status" className={styles.status}>
        {result}
      </p>
      {known && fixed && (
        <p className={styles.note}>
          {t(
            "This is not changed through a hub. Open this installation at its own address, or use its host.",
          )}
        </p>
      )}
      {known && !changes && commands.length > 0 && (
        <HostCommands commands={commands} />
      )}
    </Section>
  );
}

/** One of several things in a topic, with its controls after it. */
export function HostItem({
  name,
  details,
  children,
}: {
  name: string;
  details?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <li aria-label={name}>
      <div className={styles.item}>
        <code>{name}</code>
        {details && <small>{details}</small>}
      </div>
      {children && <div className={styles.actions}>{children}</div>}
    </li>
  );
}
