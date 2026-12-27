import {
  matchesResource,
  useResourceRoutes,
} from "#src/shared/navigation/resource-route.ts";
import { ThemeProvider } from "#src/shared/theme/theme.tsx";
import { t, translateKnown } from "#src/shared/i18n/i18n.ts";
import { LocaleProvider, useLocale } from "#src/shared/i18n/i18n-react.tsx";
import React, { useEffect, useState, type PropsWithChildren } from "react";
import { createRoot } from "react-dom/client";
import { start, type Sandbox } from "@lesomnus/payday/sandbox";
import { Provider } from "@lesomnus/payday/react";
import { Button } from "@lesomnus/nox";
import { Workspace } from "#src/app/workspace-shell.tsx";
import { HiddenSettingsTopics } from "#src/features/settings/components/use-settings-navigation.ts";
import { WorkspaceView } from "#src/app/workspace-view.tsx";
import { Connection } from "#src/shared/api/connection.ts";
import "#src/app/styles/style.css";
import "./sandbox.css";
import { boot, bootDeadline, BootTimeout } from "./sandbox-boot";
import { server } from "./sandbox-server";
import { sandboxTransport } from "./sandbox-transport";
import { sandboxTransfer } from "./sandbox-upload";
import { createClient } from "@connectrpc/connect";
import { ProjectService } from "#gen/cxz/project_svc_pb";

import {
  createHashHistory,
  RouterProvider,
  useNavigate,
} from "@tanstack/react-router";
import { createWorkspaceRouter, useWorkspaceRoute } from "#src/app/router.tsx";
import { installReactPerformanceBudget } from "#src/shared/browser/react-performance.ts";
if (import.meta.env.DEV) {
  const dispose = installReactPerformanceBudget();
  import.meta.hot?.dispose(dispose);
}

const scenarios = [
  "Project checklist",
  "Conversation",
  "Long history",
  "Approval question",
  "Simulated error",
  "Seeded random work",
  "Stopped session",
  "Other project",
];
function SandboxApp({ children }: PropsWithChildren) {
  const { sessionLocation } = useResourceRoutes();
  useLocale();
  const [seed, setSeed] = useState("42");
  const [delay, setDelay] = useState("400");
  const navigate = useNavigate();
  const route = useWorkspaceRoute();
  const [scenario, setScenario] = useState("session-1");
  const [generation, setGeneration] = useState(0);
  const [connection, setConnection] = useState<Connection>();
  useEffect(() => {
    if (!connection || !route.session) return;
    const sync = () => {
      const session = connection.inventory
        .snapshot()
        .sessions.find((s) => matchesResource(s, route.session));
      if (session) setScenario(session.runtimeId);
    };
    sync();
    return connection.inventory.subscribe(sync);
  }, [connection, route.session]);
  const [loading, setLoading] = useState("Starting sandbox…");
  // Kept rather than flashed: the first attempt stalling is the explanation for a
  // slow start, and it is worth still being on screen once the sandbox is up.
  const [stalled, setStalled] = useState(false);
  const [error, setError] = useState("");
  const [applied, setApplied] = useState({ seed: "42", delay: "400" });
  useEffect(() => {
    let canceled = false;
    let box: Sandbox | undefined;
    setConnection(undefined);
    setError("");
    setStalled(false);
    setLoading(t("Starting sandbox…"));
    const worker = new URL(String(server.worker), location.href);
    worker.searchParams.set("seed", applied.seed);
    worker.searchParams.set("delay", applied.delay);
    // Bounded, and retried once without the module cache. Starting is the one
    // step with nothing above it to notice that it never finished: a stall in
    // the module's body or in the copy kept for the next reload leaves this page
    // on "Starting sandbox…" with no error and no progress.
    // The module cache makes a person's reload fast. Under automation it cannot:
    // every page is a fresh context, so each of the sandbox's browser tests
    // would write the 23 MB module into a cache that is thrown away -- while
    // sharing the module's stream with that write. Off there, kept here.
    const cacheable = !navigator.webdriver;
    boot(
      async (cached, signal) => {
        const started = await start({
          server: { ...server, worker },
          ...(cached && cacheable ? {} : { cache: false }),
          onProgress: (v) => {
            if (!canceled && !signal.aborted)
              setLoading(
                t("Loading sandbox · {loaded} MB{total}", {
                  loaded: (v.loaded / 1048576).toFixed(1),
                  total: v.total
                    ? ` / ${(v.total / 1048576).toFixed(1)} MB`
                    : "",
                }),
              );
          },
        });
        const v = { ...started, transport: sandboxTransport(started) };
        const close = () => v.close();
        signal.addEventListener("abort", close, { once: true });
        try {
          signal.throwIfAborted();
          if (canceled) throw new Error("Sandbox start canceled");
          box = v;
          // Publishing a Go entry point does not prove the MessagePort can
          // answer requests. Keep the workspace behind the boot deadline until
          // a real RPC returns, so a stalled connection can be closed/retried.
          await createClient(ProjectService, v.transport).list(
            { size: 1 },
            { signal },
          );
          if (canceled) throw new Error("Sandbox start canceled");
          return v;
        } catch (e) {
          v.close();
          throw e;
        } finally {
          signal.removeEventListener("abort", close);
        }
      },
      {
        ms: bootDeadline(),
        onRetry: () => {
          if (canceled) return;
          setStalled(true);
          setLoading(t("Starting sandbox again, without its cache…"));
        },
      },
    )
      .then((v) => {
        if (canceled) {
          v.close();
          return;
        }
        box = v;
        setConnection(
          new Connection(
            "https://sandbox.invalid",
            v.transport,
            v.sock?.worker && sandboxTransfer(v.sock.worker),
          ),
        );
        setLoading("");
      })
      .catch((e) => {
        if (!canceled) {
          setError(
            e instanceof BootTimeout
              ? `${e.message}. Reset the sandbox to try again.`
              : String(e),
          );
          setLoading("");
        }
      });
    return () => {
      canceled = true;
      box?.close();
    };
  }, [generation, applied]);
  useEffect(() => () => connection?.dispose(), [connection]);
  async function reset() {
    if (!/^\d{1,10}$/.test(seed) || Number(seed) > 4294967295) {
      setError(t("Seed must be an integer from 0 to 4294967295."));
      return;
    }
    setConnection(undefined);
    setApplied({ seed, delay });
    setGeneration((n) => n + 1);
  }
  return (
    <div className="sandbox-shell">
      <header className="sandbox-controls">
        <strong>{t("Design sandbox")}</strong>
        <span>{t("Fake agent · no accounts or real tasks")}</span>
        <label>
          {t("Scenario")}
          <select
            aria-label={t("Scenario")}
            value={scenario}
            onChange={(e) => {
              setScenario(e.target.value);
              void navigate({
                ...sessionLocation(
                  connection?.inventory
                    .snapshot()
                    .sessions.find((s) => s.runtimeId === e.target.value) ??
                    e.target.value,
                ),
              });
            }}
          >
            {scenarios.map((s, i) => (
              <option key={s} value={`session-${i + 1}`}>
                {translateKnown(s)}
              </option>
            ))}
          </select>
        </label>
        <label>
          {t("Seed")}
          <input
            aria-label={t("Seed")}
            value={seed}
            inputMode="numeric"
            onChange={(e) => setSeed(e.target.value)}
          />
        </label>
        <label>
          {t("Pace")}
          <select
            aria-label={t("Pace")}
            value={delay}
            onChange={(e) => setDelay(e.target.value)}
          >
            <option value="100">{t("Fast")}</option>
            <option value="400">{t("Normal")}</option>
            <option value="1200">{t("Slow")}</option>
          </select>
        </label>
        <Button onClick={() => void reset()}>{t("Reset sandbox")}</Button>
      </header>
      {error && <p role="alert">{error}</p>}
      {stalled && !error && (
        <p role="note">
          {t("The first attempt stalled; this sandbox started on a retry.")}
        </p>
      )}
      {loading && <p role="status">{translateKnown(loading)}</p>}

      {connection && (
        <Provider key={connection.clientId} app={connection}>
          <Workspace
            connection={connection}
            logout={reset}
            exitLabel={t("Reset sandbox")}
          >
            {children}
          </Workspace>
        </Provider>
      )}
    </div>
  );
}
// The WASM service set has no skills or retention API.
const hiddenTopics = ["skills", "records"] as const;
const history = createHashHistory();
if (!location.hash) history.replace("/session/session-1");
const router = createWorkspaceRouter(
  { shell: SandboxApp, view: WorkspaceView },
  history,
);
createRoot(document.getElementById("root")!).render(
  <ThemeProvider>
    <LocaleProvider>
      <HiddenSettingsTopics.Provider value={hiddenTopics}>
        <RouterProvider router={router} />
      </HiddenSettingsTopics.Provider>
    </LocaleProvider>
  </ThemeProvider>,
);
