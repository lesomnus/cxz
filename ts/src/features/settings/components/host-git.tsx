import { useState } from "react";
import { Button } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostCommands } from "./host-commands";
import { HostItem, HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type GitState = {
  git: { files: number; credentials?: string[]; error?: string };
  github: {
    hosts: { host: string; user?: string; protocol: string }[];
    error?: string;
  };
  projects: { id: string; name: string; running: boolean }[];
  error?: string;
};
type Synced = {
  failed: Record<string, string>;
  synced: number;
  later: number;
};

/** What projects take over from the host's user: Git settings and gh logins. */
export function HostGit({ c, access }: { c: Connection; access?: HostAccess }) {
  const [last, setLast] = useState<{ c: Connection; synced: Synced }>();
  const synced = last?.c === c ? last.synced : undefined;
  return (
    <HostTopic<GitState>
      c={c}
      access={access}
      topic="git"
      title={t("Git and GitHub")}
      commands={[
        [
          "cxz gitconfig sync",
          t("Copies the host's Git configuration to every running project."),
        ],
      ]}
    >
      {({ git, github, projects, error }, { changes, busy, act }) => {
        const secret = git.credentials ?? [];
        return (
          <>
            <h3>{t("Git configuration")}</h3>
            {git.error ? (
              <ErrorNotice error={git.error} local />
            ) : (
              <p>
                {git.files
                  ? git.files === 1
                    ? t("The host's global configuration, from 1 file.")
                    : t(
                        "The host's global configuration, from {count} files with those it includes.",
                        { count: git.files },
                      )
                  : t("The host has no global Git configuration.")}
              </p>
            )}
            {secret.length > 0 && (
              <p>
                {t(
                  "It holds credentials in {names}, so it is copied from the host only, with `cxz gitconfig sync`.",
                  { names: secret.join(", ") },
                )}
              </p>
            )}
            {error && <ErrorNotice error={error} local />}
            {projects.length ? (
              <ul className={styles.items} aria-label={t("Projects")}>
                {projects.map((project) => (
                  <HostItem
                    key={project.id}
                    name={project.name}
                    details={
                      synced?.failed[project.id] ? (
                        <ErrorNotice error={synced.failed[project.id]!} local />
                      ) : !project.running ? (
                        t("Gets it when it starts next")
                      ) : synced ? (
                        t("Copied")
                      ) : (
                        t("Running: gets it with the next copy")
                      )
                    }
                  />
                ))}
              </ul>
            ) : (
              !error && <p>{t("No projects.")}</p>
            )}
            {changes && !secret.length && !git.error && (
              <div className={styles.actions}>
                <Button
                  loading={busy}
                  disabled={busy}
                  onClick={() =>
                    void act(async () => {
                      setLast(undefined);
                      const synced = await changeHost<Synced>(
                        c,
                        "git/sync",
                        {},
                        "POST",
                      );
                      setLast({ c, synced });
                      const failed = Object.keys(synced.failed).length;
                      const copied =
                        synced.synced === 1
                          ? t("Copied to 1 running project.")
                          : t("Copied to {count} running projects.", {
                              count: synced.synced,
                            });
                      if (failed)
                        return {
                          warning: `${copied} ${t("{count} failed, as shown.", { count: failed })}`,
                        };
                      return !synced.later
                        ? copied
                        : `${copied} ${
                            synced.later === 1
                              ? t("1 more gets it when it starts.")
                              : t("{count} more get it when they start.", {
                                  count: synced.later,
                                })
                          }`;
                    })
                  }
                >
                  {t("Copy Git configuration")}
                </Button>
              </div>
            )}
            <p className={styles.note}>
              {t(
                "New Git commands use it at once; agents are not restarted. The settings of a container or repository still win.",
              )}
            </p>
            <h3>{t("GitHub CLI login")}</h3>
            {github.error ? (
              <ErrorNotice error={github.error} local />
            ) : github.hosts.length ? (
              <ul className={styles.items} aria-label={t("GitHub CLI login")}>
                {github.hosts.map(({ host, user, protocol }) => (
                  <HostItem
                    key={host}
                    name={host}
                    details={`${user || t("Unknown user")} · ${protocol}`}
                  />
                ))}
              </ul>
            ) : (
              <p>{t("The host is not logged in with gh.")}</p>
            )}
            <p className={styles.note}>
              {t(
                "Copying the login hands its token to projects, which is done on the host. The token is never shown here.",
              )}
            </p>
            <HostCommands
              commands={[
                [
                  "cxz github sync",
                  t(
                    "Copies the host's gh logins to every running project; the others get them when they start.",
                  ),
                ],
              ]}
            />
          </>
        );
      }}
    </HostTopic>
  );
}
