import { useEffect, useRef, useState } from "react";
import { ConnectError } from "@connectrpc/connect";
import { Button, Section } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { useResourceInventory } from "#src/shared/api/resource-inventory.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { eachOf, type Standing, standingOf } from "../project-standing";
import { HostItem } from "./host-topic";
import styles from "./installation-settings.module.css";

type Answer = Standing | { error: string };

/** Which projects use the default template, and whose container is of old files. */
export function ProjectStandings({ c }: { c: Connection }) {
  const inventory = useResourceInventory(c);
  const [answers, setAnswers] = useState<ReadonlyMap<string, Answer>>();
  const [busy, setBusy] = useState(false);
  const running = useRef<AbortController>(undefined);
  useEffect(() => () => running.current?.abort(), []);
  const { projects } = inventory;

  async function check() {
    const controller = new AbortController();
    const { signal } = controller;
    running.current = controller;
    setBusy(true);
    setAnswers(new Map());
    await eachOf(projects, 3, async (project) => {
      if (signal.aborted) return;
      const handle = projectId(project);
      const answer = await c.installation
        .renderDevcontainer(
          { handle, brief: true },
          { signal, timeoutMs: 30_000, ...errorNotificationOptions(false) },
        )
        .then(standingOf, (error: unknown) => ({
          error: ConnectError.from(error).rawMessage,
        }));
      if (!signal.aborted)
        setAnswers((known) => new Map(known).set(handle, answer));
    });
    if (!signal.aborted) setBusy(false);
  }
  return (
    <Section
      className={styles.section}
      aria-label={t("Project containers")}
      aria-busy={busy}
    >
      <h2>{t("Project containers")}</h2>
      <p className={styles.note}>
        {t(
          "Which projects use the default template, and whose container was made with files that have changed since. Recreate those from the project's page: it ends what runs in them.",
        )}
      </p>
      {answers && (
        <ul className={styles.items} aria-label={t("Projects")}>
          {projects.map((project) => (
            <HostItem
              key={projectId(project)}
              name={project.name || project.alias}
              details={<Details answer={answers.get(projectId(project))} />}
            />
          ))}
        </ul>
      )}
      {!inventory.loading.projects && !projects.length && (
        <p>{t("No projects.")}</p>
      )}
      <div className={styles.actions}>
        <Button
          loading={busy}
          disabled={busy || !projects.length}
          onClick={() => void check()}
        >
          {t("Check projects")}
        </Button>
      </div>
    </Section>
  );
}

function Details({ answer }: { answer?: Answer }) {
  if (!answer) return t("Loading…");
  if ("error" in answer) return <ErrorNotice error={answer.error} local />;
  const { defaultTemplate, outdated } = answer;
  if (defaultTemplate === undefined && outdated === undefined)
    return t("Not known: its Manager is older, or its files cannot be read.");
  return [
    defaultTemplate === undefined
      ? undefined
      : defaultTemplate
        ? t("Uses the default template")
        : t("Has a devcontainer of its own"),
    outdated === undefined
      ? t("No container, or none to compare")
      : outdated
        ? t("Needs to be recreated")
        : t("Up to date"),
  ]
    .filter(Boolean)
    .join(" · ");
}
