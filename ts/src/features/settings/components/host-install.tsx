import { useId, useState } from "react";
import { Form, FormField } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import type { HostAccess } from "#src/shared/api/host.ts";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import {
  cleanRoot,
  installCommand,
  type InstallScope,
  within,
} from "../install-scope";
import { HostCommands } from "./host-commands";
import { HostItem, HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

/** What the installation covers, and what another root would do to it. */
export function HostInstall({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  return (
    <HostTopic<InstallScope>
      c={c}
      access={access}
      topic="install"
      title={t("Manager installation")}
      commands={[]}
    >
      {(scope) => <Scope scope={scope} />}
    </HostTopic>
  );
}

function Scope({ scope }: { scope: InstallScope }) {
  const id = useId();
  const [typed, setTyped] = useState("");
  const root = cleanRoot(typed);
  const outside = root
    ? scope.projects.filter((project) => !within(root, project.workspace))
    : [];
  return (
    <>
      <ResourceFields
        rows={[
          {
            label: t("Workspace root"),
            value: scope.workspace_root,
            fullWidth: true,
          },
          { label: t("Manager image"), value: scope.image, fullWidth: true },
          [t("Container"), scope.container],
          [t("State"), scope.state],
          [t("Projects"), String(scope.projects.length)],
        ]}
      />
      {scope.error && <ErrorNotice error={scope.error} local />}
      {scope.pending && (
        <ErrorNotice
          error={t(
            "An installation with root {root} and image {image} was started and is not what runs. Run `cxz install` on the host to see why.",
            {
              root: scope.pending.workspace_root,
              image: scope.pending.image,
            },
          )}
          local
        />
      )}
      <p className={styles.note}>
        {t(
          "Projects can only be directories of the host inside the workspace root, and only those are given to the Manager. The Manager image is this installation's version; changing it is a version switch.",
        )}
      </p>
      <Form columns={1} aria-label={t("Preview another workspace root")}>
        <FormField
          label={t("Preview another workspace root")}
          htmlFor={`${id}-root`}
        >
          <input
            id={`${id}-root`}
            value={typed}
            autoComplete="off"
            placeholder="/home/me/projects"
            onChange={(event) => setTyped(event.target.value)}
          />
        </FormField>
      </Form>
      {typed.trim() && !root && (
        <p>{t("Enter an absolute path without . and ...")}</p>
      )}
      {root && root === cleanRoot(scope.workspace_root) && (
        <p>{t("This is the root it has.")}</p>
      )}
      {root && root !== cleanRoot(scope.workspace_root) && (
        <>
          {outside.length ? (
            <>
              <p>
                {t(
                  "These projects would be outside. Nothing of them is moved or deleted, but the Manager no longer sees their files: setting up or recreating their containers fails until the root covers them again.",
                )}
              </p>
              <ul
                className={styles.items}
                aria-label={t("Projects outside the new root")}
              >
                {outside.map((project) => (
                  <HostItem
                    key={project.workspace}
                    name={project.workspace}
                    details={
                      project.name +
                      " · " +
                      (project.running ? t("Running") : t("Stopped"))
                    }
                  />
                ))}
              </ul>
            </>
          ) : (
            <p>{t("Every project of this installation stays inside it.")}</p>
          )}
          <p>
            {t(
              "It takes a reinstallation on the host, which checks the path and that the Manager is its own. The Manager is replaced and this page reconnects; data and containers are kept.",
            )}
          </p>
          <HostCommands
            commands={[
              [
                installCommand(root, scope.image),
                t(
                  "Replaces the Manager with the same image and the new root. Run it when no work is in progress.",
                ),
              ],
            ]}
          />
        </>
      )}
    </>
  );
}
