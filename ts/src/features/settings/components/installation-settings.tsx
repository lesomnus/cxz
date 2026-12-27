import { useEffect, useRef, useState } from "react";
import { Button, Section, SectionGroup } from "@lesomnus/nox";
import { EngineMode, type EngineInfo } from "#gen/cxz/installation_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { hostAccess } from "#src/shared/api/host.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { ask, engineControls, pruneSummary } from "../installation";
import { loadState, useReservedHeight } from "../use-reserved-height";
import { HostAccessSection } from "./host-access";
import { HostCommands } from "./host-commands";
import { HostDevcontainer } from "./host-devcontainer";
import { HostShare } from "./host-share";
import { HostAudit } from "./host-audit";
import { HostGateway } from "./host-gateway";
import { HostRelay } from "./host-relay";
import { HostInstall } from "./host-install";
import { HostGit } from "./host-git";
import { HostEngine } from "./host-engine";
import { HostTelemetry } from "./host-telemetry";
import { HostUpdates } from "./host-updates";
import { ProjectStandings } from "./project-standings";
import { ModelDefaults } from "./model-defaults";
import styles from "./installation-settings.module.css";

// As long as `cxz docker up` waits; a first start pulls the engine's image.
const actionTimeout = 3 * 60_000;

/** Every topic is mounted at once, and asking an engine about itself is slow. */
function useSeen() {
  const element = useRef<HTMLElement>(null);
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    if (seen || !element.current) return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setSeen(true);
    });
    observer.observe(element.current);
    return () => observer.disconnect();
  }, [seen]);
  return [element, seen] as const;
}

export function InstallationSettings({ c }: { c: Connection }) {
  const [section, seen] = useSeen();
  const version = useRemote(
    (signal) =>
      ask(
        c.installation.version(
          {},
          { signal, timeoutMs: 10_000, ...errorNotificationOptions(false) },
        ),
      ),
    [c],
    { enabled: seen },
  );
  const forbidden = version.data?.kind === "forbidden";
  const build = version.data?.kind === "ready" ? version.data.value : undefined;
  const kubernetes = build?.projectBackend === "kubernetes";
  const host = useRemote((signal) => hostAccess(c, signal), [c], {
    // The sandbox has no gateway, and Kubernetes no host to change.
    enabled:
      seen && !!version.data && !forbidden && !kubernetes && !c.inProcess,
  });
  // Until it is known what there is; from then on each part has its own room.
  const element = useReservedHeight<HTMLElement>(
    `installation ${c.baseUrl}`,
    loadState(
      seen && !!version.data && !(host.loading && !host.data),
      version.error,
    ),
    2400,
  );
  return (
    <section
      ref={(node) => {
        section.current = element.current = node;
      }}
      id="settings-installation"
      className="settings-editor-body"
      data-settings-topic="installation"
      aria-labelledby="settings-installation-title"
    >
      <header>
        <div>
          <h1 id="settings-installation-title">{t("Installation")}</h1>
          <small>
            {t(
              "The server behind the selected connection, shared by everyone who uses it.",
            )}
          </small>
        </div>
      </header>
      {forbidden ? (
        <Section className={styles.section}>
          <p>
            {t(
              "Only an administrator of this hub can see and control its installation.",
            )}
          </p>
        </Section>
      ) : (
        <SectionGroup>
          <Section
            className={styles.section}
            aria-label={t("Version")}
            aria-busy={version.loading}
          >
            <h2>{t("Version")}</h2>
            {version.error ? (
              <>
                <ErrorNotice error={version.error} local />
                <div className={styles.actions}>
                  <Button onClick={() => void version.reload()}>
                    {t("Retry")}
                  </Button>
                </div>
              </>
            ) : version.data && !build ? (
              <p>{t("This installation does not report its version.")}</p>
            ) : (
              <ResourceFields
                rows={[
                  [t("Version"), build ? build.version : "…"],
                  {
                    label: t("Revision"),
                    value: build ? build.revision : "…",
                    identifier: !!build,
                    identifierLength: 12,
                  },
                  ...(kubernetes
                    ? []
                    : [
                        [t("Channel"), build ? build.channel : "…"] as const,
                        [
                          t("Pinned version"),
                          build ? build.pin || t("Not pinned") : "…",
                        ] as const,
                      ]),
                ]}
              />
            )}
            {build?.error && <ErrorNotice error={build.error} local />}
            {build && (kubernetes ? <KubernetesUpdate /> : <VersionCommands />)}
          </Section>
          <ModelDefaults c={c} ready={seen && !version.loading} />
          <Engine
            c={c}
            ready={seen && !version.loading}
            kubernetes={kubernetes}
            hostSettings={
              host.data?.host === "ready" && host.data.topics.includes("engine")
            }
          />
          {!kubernetes && !c.inProcess && (
            <HostAccessSection
              access={host.data}
              known={!host.loading && !host.error && !!version.data}
              error={host.error}
              retry={() => void host.reload()}
            />
          )}
          <HostAudit c={c} access={host.data} />
          <HostShare c={c} access={host.data} />
          <HostGateway c={c} access={host.data} />
          <HostRelay c={c} access={host.data} />
          <HostInstall c={c} access={host.data} />
          <HostGit c={c} access={host.data} />
          <HostEngine c={c} access={host.data} />
          <HostUpdates c={c} access={host.data} />
          <HostTelemetry c={c} access={host.data} />
          <HostDevcontainer c={c} access={host.data} />
          {build && !kubernetes && <ProjectStandings c={c} />}
        </SectionGroup>
      )}
    </section>
  );
}

function KubernetesUpdate() {
  return (
    <p className={styles.note}>
      {t(
        "On Kubernetes the version is the image tag of the manager's Deployment. Change it where the installation is declared.",
      )}
    </p>
  );
}

function VersionCommands() {
  const commands = [
    ["cxz use", t("Shows what is installed and its channel or pin.")],
    [
      "cxz use @edge",
      t(
        "Switches now to a channel (@edge, @stable) or a version. It restarts the manager, this web page's server, projects and sessions, and interrupts running work.",
      ),
    ],
    [
      "cxz self-update check --server",
      t("Looks for a newer build on the channel without restarting anything."),
    ],
    [
      "cxz self-update apply --server",
      t(
        "Updates the manager to that build once sessions are idle, instead of at the next daily check.",
      ),
    ],
  ] as const;
  return (
    <>
      <p className={styles.note}>
        {t(
          "The version is changed on the installation's own host, not from the web: a switch interrupts running work and replaces the server of this page.",
        )}
      </p>
      <HostCommands commands={commands} />
    </>
  );
}

function Engine({
  c,
  ready,
  kubernetes,
  hostSettings,
}: {
  c: Connection;
  ready: boolean;
  kubernetes: boolean;
  /** Whether the host's own settings of the engine are shown below. */
  hostSettings: boolean;
}) {
  const engine = useRemote(
    (signal) =>
      ask(
        c.installation.engine(
          {},
          { signal, timeoutMs: 30_000, ...errorNotificationOptions(false) },
        ),
      ),
    [c],
    { enabled: ready && !kubernetes },
  );
  const [confirm, setConfirm] = useState<"stop" | "prune">();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState("");
  const kind = kubernetes ? "unavailable" : engine.data?.kind;
  const info = engine.data?.kind === "ready" ? engine.data.value : undefined;
  const options = {
    timeoutMs: actionTimeout,
    ...errorNotificationOptions(false),
  };

  async function act(run: () => Promise<string>) {
    setBusy(true);
    setError("");
    setResult("");
    try {
      setResult(await run());
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
      // A call that failed may still have reached the engine.
      void engine.reload();
    }
    return true;
  }
  const start = () =>
    act(async () => {
      // Without settings of its own, a start applies the saved ones.
      await c.installation.startEngine({}, options);
      return t("Docker engine started.");
    });
  const stop = () =>
    act(async () => {
      await c.installation.stopEngine({}, options);
      return t("Docker engine stopped.");
    });
  const prune = () =>
    act(async () => {
      const { status } = await c.installation.pruneEngine({}, options);
      return pruneSummary(status) || t("Build cache cleaned.");
    });

  const element = useReservedHeight<HTMLElement>(
    `engine ${c.baseUrl}`,
    loadState(!!kind, engine.error),
    220,
  );
  return (
    <Section
      ref={element}
      className={styles.section}
      aria-label={t("Docker engine")}
      aria-busy={busy || engine.loading}
    >
      <h2>{t("Docker engine")}</h2>
      {kind === "forbidden" ? (
        <p>
          {t(
            "Only an administrator of this hub can see and control its installation.",
          )}
        </p>
      ) : kind === "unavailable" ? (
        <p>
          {kubernetes
            ? t(
                "Not available here: projects on Kubernetes run as pods, without a shared Docker engine.",
              )
            : t(
                "Not available here: this installation has no shared Docker engine.",
              )}
        </p>
      ) : kind === "unsupported" ? (
        <p>{t("This installation does not report its Docker engine.")}</p>
      ) : engine.error ? (
        <>
          <ErrorNotice error={engine.error} local />
          <div className={styles.actions}>
            <Button onClick={() => void engine.reload()}>{t("Retry")}</Button>
          </div>
        </>
      ) : (
        <EngineStatus
          info={info}
          busy={busy || engine.loading}
          hostSettings={hostSettings}
          start={() => void start()}
          confirm={setConfirm}
          refresh={() => {
            setError("");
            setResult("");
            void engine.reload();
          }}
        />
      )}
      {error && <ErrorNotice error={error} local />}
      <p role="status" className={styles.status}>
        {result}
      </p>
      {confirm === "stop" && (
        <ConfirmationDialog
          title={t("Stop Docker engine")}
          confirmLabel={t("Stop")}
          execute={stop}
          close={() => setConfirm(undefined)}
        >
          <p>
            {t(
              "Every project of this installation shares this engine. Docker builds and containers running in it are interrupted.",
            )}
          </p>
          <p>
            {t(
              "Images, volumes and build cache are kept. Starting a project starts the engine again while its mode is on.",
            )}
          </p>
        </ConfirmationDialog>
      )}
      {confirm === "prune" && (
        <ConfirmationDialog
          title={t("Clean build cache")}
          confirmLabel={t("Clean")}
          execute={prune}
          close={() => setConfirm(undefined)}
        >
          <p>
            {t(
              "All unused build cache of the shared Docker engine is deleted, so the next builds in every project take longer. Images, containers and volumes are kept.",
            )}
          </p>
        </ConfirmationDialog>
      )}
    </Section>
  );
}

function EngineStatus({
  info,
  busy,
  hostSettings,
  start,
  confirm,
  refresh,
}: {
  info?: EngineInfo;
  busy: boolean;
  hostSettings: boolean;
  start: () => void;
  confirm: (action: "stop" | "prune") => void;
  refresh: () => void;
}) {
  const controls = info && engineControls(info);
  const value = (read: (info: EngineInfo) => string) =>
    info ? read(info) : "…";
  return (
    <>
      <ResourceFields
        rows={[
          [
            t("State"),
            value(({ state, health }) => {
              const label =
                state === "running"
                  ? t("Running")
                  : state === "stopped"
                    ? t("Stopped")
                    : t("Not running");
              return health ? `${label} · ${health}` : label;
            }),
          ],
          [
            t("Mode"),
            value(({ mode }) =>
              mode === EngineMode.DIND
                ? "dind"
                : mode === EngineMode.OFF
                  ? "off"
                  : t("Unknown"),
            ),
          ],
          {
            label: t("Image"),
            value: value(({ image }) => image),
            fullWidth: true,
          },
          ...(controls?.imageDiffers
            ? [
                {
                  label: t("Image after a restart"),
                  value: info!.configuredImage,
                  fullWidth: true,
                },
              ]
            : []),
          ...(controls?.running
            ? [
                [t("Build cache"), info!.buildCache] as const,
                [t("Reclaimable"), info!.reclaimable] as const,
              ]
            : []),
        ]}
      />
      {info?.usageError && <ErrorNotice error={info.usageError} local />}
      {info?.mode === EngineMode.OFF && !controls?.running && (
        <p>{t("The engine is turned off in the settings of its host.")}</p>
      )}
      <div className={styles.actions}>
        {controls?.running ? (
          <>
            <Button disabled={busy} onClick={() => confirm("stop")}>
              {t("Stop")}
            </Button>
            <Button disabled={busy} onClick={() => confirm("prune")}>
              {t("Clean build cache")}
            </Button>
          </>
        ) : (
          <Button
            loading={busy && !!info}
            disabled={busy || !controls?.canStart}
            onClick={start}
          >
            {t("Start")}
          </Button>
        )}
        <Button disabled={busy} onClick={refresh}>
          {t("Refresh")}
        </Button>
      </div>
      {!hostSettings && (
        <p className={styles.note}>
          {t(
            "Mode, image and override belong to settings.jsonc on the installation's host, and `cxz docker up` publishes them from there. A change saved here would be overwritten, so edit them with `cxz edit` on that host.",
          )}
        </p>
      )}
    </>
  );
}
