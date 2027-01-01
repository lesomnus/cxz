import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { isAPIError } from "#src/shared/errors/client-errors.ts";
import { diagnosticText } from "#src/shared/logs/log-entry.ts";
import { useResourceRoutes } from "#src/shared/navigation/resource-route.ts";
import {
  projectId as projectUUID,
  projectRef,
} from "#src/shared/api/project-id.ts";
import { EventView } from "./event-view";
import {
  eventSource,
  snapshotSource,
  eventListSource,
} from "#src/features/session/model/event-source.ts";
import errorStyles from "./activity-card.module.css";
import { attachSummaries } from "#src/features/session/model/session-aux.ts";
import { useSessionAux } from "#src/features/session/model/use-session-aux.ts";
import { QuestionCard } from "#src/features/session/questions/question-card.tsx";
import { ApprovalControls } from "#src/features/session/questions/approval-controls.tsx";
import { ApprovalSummary } from "#src/features/session/questions/approval-summary.tsx";
import {
  centralLoginMessage,
  requiredCentralLogin,
  requiredSessionLogin,
} from "#src/features/accounts/login-required.ts";
import { ConversationComposer } from "#src/features/session/composer/conversation-composer.tsx";
import {
  downloadArgument,
  type LookupPaths,
} from "#src/features/session/composer/composer-paths.ts";
import {
  containerDownload,
  saveContainerDownload,
} from "#src/features/session/composer/composer-download.ts";
import { SessionMenu } from "#src/features/session/components/session-menu.tsx";
import { SessionAccountDialog } from "#src/features/session/components/session-account-dialog.tsx";
import { SessionPermissionDialog } from "#src/features/session/components/session-permission-dialog.tsx";
import {
  canChangePermission,
  changePermission,
} from "#src/features/session/model/session-permission.ts";
import { accountRef, keepsToken } from "#src/features/accounts/account-data.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import { Button } from "@lesomnus/nox";
import { Code, ConnectError } from "@connectrpc/connect";
import { authenticationRequired } from "#src/features/session/model/session-auth.ts";
import {
  isSessionRunning,
  manageSession,
  prepareSessionLogin,
  sessionLoginSnapshot,
  sessionStartLabel,
  type SessionOperation,
} from "#src/features/session/model/session-actions.ts";
import { performSessionControl } from "#src/features/session/model/session-control-batch.ts";
import { useNavigate, useRouter } from "@tanstack/react-router";
import { useRouteConnections, useWorkspaceRoute } from "#src/app/router.tsx";
import {
  SessionFork,
  type ForkTarget,
} from "#src/features/session/components/session-fork.tsx";
import { t, translateKnown } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import React, {
  useCallback,
  useContext,
  useEffect,
  useEffectEvent,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { useQuery } from "@lesomnus/payday/react";
import {
  SessionService,
  SessionRefSchema,
  type SessionModelsReply,
} from "#gen/cxz/session_svc_pb";
import { refreshModels } from "#src/features/session/model/model-refresh.ts";
import type { Account } from "#gen/cxz/account_pb";
import type { Project } from "#gen/cxz/project_pb";
import type { Session, SessionEvent } from "#gen/cxz/session_pb";
import { Connection, ref } from "#src/shared/api/connection.ts";
import { deliveryUnknown } from "#src/shared/api/delivery.ts";
import {
  type HistoryPage,
  type LoadEventDetails,
} from "#src/features/session/model/session-history.ts";
import { create } from "@bufbuild/protobuf";
import { SessionEventSchema } from "#gen/cxz/session_pb";
import {
  isQuestionEvent,
  mergeEvents,
  payload,
  pendingAfter,
} from "#src/features/session/model/journal.ts";
import { mergeMetadata } from "#src/features/session/model/session-metadata.ts";
import { sessionInfo } from "#src/features/session/model/session-info.ts";
import {
  ModelSettings,
  modelCatalog,
} from "#src/features/session/composer/model-settings.tsx";
import { UsageInfo } from "#src/features/session/composer/usage-info.tsx";

import { sessionCommands } from "#src/features/session/composer/composer-commands.ts";
import { useSendMotion } from "./send-motion";
import {
  WorkspaceTerminal,
  terminalShortcut,
} from "#src/features/workspace/terminal/workspace-terminal.tsx";
import {
  FloatingCardProvider,
  FloatingCardHost,
} from "#src/features/session/cards/floating-card.tsx";
import { composerPrompt } from "#src/features/session/composer/composer-code.ts";
import { key } from "@lesomnus/payday/store";
import { transcriptRows } from "#src/features/session/model/tool-activity.ts";
import { Transcript } from "./transcript";
import { ConversationLoading } from "./conversation-loading";
import { ConversationAsleep } from "./conversation-asleep";
import { atScrollBottom } from "./scroll-physics";
import {
  uploadFile,
  type UploadProgress,
} from "#src/features/session/composer/composer-upload.ts";
import { secretFiles } from "#src/features/session/composer/secret-paste.ts";
import { attachmentsReady } from "#src/features/session/composer/composer-pastes.ts";
import { QueuedMessage } from "#src/features/session/components/queued-message.tsx";
import { AuxiliaryControls } from "#src/features/auxiliary/auxiliary-controls.tsx";
import { UsageReport } from "#src/features/activity/usage-report.tsx";
import { BackgroundReport } from "#src/features/activity/background-report.tsx";
import { useSessionBackground } from "#src/features/session/model/use-session-background.ts";
import { backgroundAvailable } from "#src/features/session/model/background-availability.ts";
import { useVisibleApprovals } from "#src/features/session/model/use-visible-approvals.ts";
import { MemoryLibrary } from "#src/features/memory/memory-library.tsx";
import { LoginPanel } from "#src/features/accounts/login-panel.tsx";
import { useFloatingCard } from "#src/features/session/cards/floating-card.tsx";
import { WorkspaceContext } from "#src/app/workspace-context.tsx";
import { SecretInput } from "#src/features/session/composer/secret-input.tsx";
import { pasteRanges } from "#src/features/session/composer/composer-pastes.ts";
import { SessionSearch } from "./session-search";

type ConversationProps = {
  c: Connection;
  id: string;
  projects: Project[];
  /** What starts a project that is asleep; nothing for one that is not. */
  waker?: (project: Project) => (() => Promise<unknown>) | undefined;
};
type ForkRequest = {
  source: string;
  run: string;
  signature: string;
  clientId: string;
};

function forkFailure(error: unknown) {
  const failure = ConnectError.from(error);
  const detail =
    diagnosticText(failure.rawMessage).trim() || Code[failure.code];
  if (
    [
      Code.Canceled,
      Code.Unknown,
      Code.DeadlineExceeded,
      Code.Internal,
      Code.Unavailable,
      Code.DataLoss,
    ].includes(failure.code)
  )
    return t(
      "Could not confirm the fork. {error} Check the session list before retrying.",
      {
        error: detail,
      },
    );
  return t("Fork failed. {error}", { error: detail });
}

export function Conversation(props: ConversationProps) {
  useLocale();
  return (
    <FloatingCardProvider key={props.id}>
      <ConversationContent {...props} />
    </FloatingCardProvider>
  );
}
function ConversationContent({ c, id, projects, waker }: ConversationProps) {
  const { sessionLocation, resourceLocation, accountLocation } =
    useResourceRoutes();
  const conversationArea = useRef<HTMLElement>(null);
  useLocale();
  const navigate = useNavigate();
  const router = useRouter();
  const openCard = useFloatingCard();
  const workspaceContext = useContext(WorkspaceContext);
  const feed = useMemo(() => c.conversations.get(id), [c, id]);
  const cached = useSyncExternalStore(feed.subscribe, feed.snapshot);
  const {
    events,
    metadata,
    pending,
    gap,
    status,
    loading: initialLoad,
    executionState,
    turn,
    queued,
    permissionMode: followedMode,
  } = cached;
  const { setEvents, setMetadata, setPending, setQueued } = feed;
  const { seq: requestedSeq } = useWorkspaceRoute();
  const connections = useRouteConnections();
  const openedSearch = useRef("");
  const [sending, setSending] = useState(false);
  const current = useQuery(SessionService.method.get, {
    ref: ref(id),
    select: { all: true, project: { all: true }, account: { all: true } },
  });
  const catalogRun = useRef("");
  const history = feed.history;
  const newest = feed.newest;
  const loadDetails = useCallback<LoadEventDetails>(
    (seq, signal) => history.details(seq, signal),
    [history],
  );
  const tension = useRef(0);
  const scrollMotion = useRef(0);
  const composerInput = useRef<HTMLDivElement>(null);
  const composer = useRef<HTMLFormElement>(null);
  const downloadRequest = useRef<AbortController | null>(null);
  useEffect(() => () => downloadRequest.current?.abort(), []);
  const visibleApprovals = useVisibleApprovals(pending);
  const permissionRequests = visibleApprovals.filter(
    (event) => !isQuestionEvent(event),
  );
  const backgroundEnabled = backgroundAvailable(current.data, projects);
  const background = useSessionBackground(
    c,
    current.data?.id,
    turn.runId || current.data?.status?.runId || "",
    backgroundEnabled,
  );
  const [error, setError] = useState("");
  const [loginAccount, setLoginAccount] = useState("");
  const [draft, setDraft] = useState(c.drafts.get(id) ?? "");
  const [busy, setBusy] = useState(false);
  const [terminalVisible, setTerminalVisible] = useState(false);
  const [terminalActivated, setTerminalActivated] = useState(false);
  const [accountDialog, setAccountDialog] = useState(false);
  const [permissionDialog, setPermissionDialog] = useState(false);
  const [forkOpen, setForkOpen] = useState(false);
  const terminalVisibleRef = useRef(false);
  function showTerminal(show: boolean) {
    terminalVisibleRef.current = show;
    if (show) setTerminalActivated(true);
    setTerminalVisible(show);
    if (!show)
      composerInput.current
        ?.querySelector<HTMLTextAreaElement>("textarea")
        ?.focus();
  }
  useEffect(() => {
    const keydown = (event: KeyboardEvent) => {
      if (!terminalShortcut(event)) return;
      event.preventDefault();
      event.stopPropagation();
      if (!event.repeat) showTerminal(!terminalVisibleRef.current);
    };
    document.addEventListener("keydown", keydown, true);
    return () => document.removeEventListener("keydown", keydown, true);
  }, []);
  const [follow, setFollow] = useState(feed.follow.current);
  const [latestShown, setLatestShown] = useState(
    feed.latestTravel.current.shown,
  );
  const latestTravel = feed.latestTravel;
  useEffect(() => {
    if (!follow) return;
    latestTravel.current = { shown: false, distance: 0 };
    setLatestShown(false);
  }, [follow]);
  const pane = useRef<HTMLDivElement>(null);
  const sendMotion = useSendMotion({
    source: composerInput,
    pane,
    events,
    draft,
  });
  const lock = useRef(false);
  const historyRequest = useRef<AbortController | null>(null);
  const [precedingPrompt, setPrecedingPrompt] = useState<
    | {
        before: bigint;
        through: bigint;
        event?: SessionEvent;
      }
    | undefined
  >(feed.preceding);
  const precedingRef = useRef<typeof precedingPrompt>(feed.preceding);
  const [jumpTarget, setJumpTarget] = useState<string>();
  const [searchMatches, setSearchMatches] = useState<readonly string[]>([]);
  const jumpInset = useRef(18);
  const floor = feed.floor;
  const latestSeq = feed.latestSeq;
  const detached = feed.detached;
  const eventsRef = useRef(events);
  eventsRef.current = events;
  const followRef = feed.follow;
  followRef.current = follow;
  const firstSeq = events[0]?.seq;
  useEffect(() => {
    const acknowledge = () => {
      c.attention.setReading(
        follow &&
          status === "Live" &&
          !document.activeElement?.closest(".workspace-terminal") &&
          document.visibilityState === "visible" &&
          document.hasFocus()
          ? id
          : "",
        latestSeq.current,
      );
    };
    acknowledge();
    document.addEventListener("visibilitychange", acknowledge);
    window.addEventListener("focus", acknowledge);
    window.addEventListener("blur", acknowledge);
    document.addEventListener("focusin", acknowledge);
    return () => {
      c.attention.setReading("");
      document.removeEventListener("visibilitychange", acknowledge);
      window.removeEventListener("focus", acknowledge);
      window.removeEventListener("blur", acknowledge);
      document.removeEventListener("focusin", acknowledge);
    };
  }, [c, id, follow, status, events, turn, terminalVisible]);
  useEffect(() => {
    if (firstSeq === undefined) return;
    const known = feed.preceding ?? precedingRef.current;
    if (known && known.before <= firstSeq && firstSeq <= known.through) {
      precedingRef.current = known;
      setPrecedingPrompt(known);
      return;
    }
    const through =
      events.find((event) => event.kind === "input")?.seq ??
      events.at(-1)!.seq + 1n;
    const remember = (event?: SessionEvent) => {
      const next = { before: firstSeq, through, event };
      feed.preceding = next;
      precedingRef.current = next;
      setPrecedingPrompt(next);
    };
    const controller = new AbortController();
    // Resolve just the prompt preceding the cached window, retaining one event.
    // This read-only lookup does not prepend rows or change scrollbar geometry.
    void (async () => {
      const page = await history.page(
        { beforeSeq: firstSeq, limit: 1, snapshotSeq: latestSeq.current },
        controller.signal,
      );
      if (!controller.signal.aborted)
        remember(
          page.events[0]?.kind === "input"
            ? page.events[0]
            : page.precedingInput,
        );
    })().catch((e) => {
      if (!controller.signal.aborted)
        setError(
          t("Cannot load preceding input: {error}", { error: String(e) }),
        );
    });
    return () => controller.abort();
  }, [c, id, firstSeq, history]);

  async function showPrompt(seq: string, inset = 18, matchVisible = false) {
    historyRequest.current?.abort();
    const controller = new AbortController();
    historyRequest.current = controller;
    pane.current?.dispatchEvent(new Event("scroll-jump"));
    followRef.current = false;
    setFollow(false);
    if (events.some((event) => event.seq.toString() === seq)) {
      jumpInset.current = inset;
      if (!matchVisible) setJumpTarget(seq);
      historyRequest.current = null;
      return;
    }
    try {
      const target = BigInt(seq);
      const page = await history.page(
        { afterSeq: target - 1n, snapshotSeq: latestSeq.current },
        controller.signal,
      );
      if (controller.signal.aborted) return;
      rememberPage(page);
      if (!page.events.some((event) => event.seq === target)) {
        setError(t("This message is no longer available in retained history."));
        return;
      }
      detached.current = page.hasNewer;
      rememberMetadata(page.events);
      setEvents(page.events);
      jumpInset.current = inset;
      setJumpTarget(seq);
    } catch (e) {
      if (!controller.signal.aborted)
        setError(t("Cannot open message: {error}", { error: String(e) }));
    } finally {
      if (historyRequest.current === controller) historyRequest.current = null;
    }
  }

  useEffect(() => {
    if (
      !requestedSeq ||
      status !== "Live" ||
      openedSearch.current === requestedSeq
    )
      return;
    openedSearch.current = requestedSeq;
    void showPrompt(requestedSeq);
  }, [requestedSeq, status]);

  function rememberPage(page: HistoryPage) {
    feed.rememberPage(page);
    precedingRef.current = feed.preceding;
    setPrecedingPrompt(feed.preceding);
  }
  function atLatest(rows: SessionEvent[]) {
    const last = rows.at(-1)?.seq ?? 0n;
    return (
      last >= latestSeq.current ||
      (last >= newest.current.anchor &&
        newest.current.through >= latestSeq.current)
    );
  }
  function rememberMetadata(rows: SessionEvent[]) {
    setMetadata((old) => mergeMetadata(old, rows));
  }
  function updateShadow() {
    const el = pane.current,
      input = composerInput.current;
    const area = el?.parentElement;
    if (!el || !input || !area) return;
    const topFade = area.querySelector<HTMLElement>(
      ":scope > .transcript-fade-top",
    );
    const bottomFade = area.querySelector<HTMLElement>(
      ":scope > .transcript-fade-bottom",
    );
    if (!topFade || !bottomFade) return;
    // Read geometry before painting either fade. An inherited variable on the
    // transcript area invalidates every message's style on each scroll frame.
    const inputHeight = input.offsetHeight;
    const depth = Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight);
    const pull = Math.min(1, Math.abs(tension.current) / 20);
    const ramp = (distance: number) => {
      const n = Math.min(1, Math.max(0, distance) / 160);
      return n * n * (3 - 2 * n);
    };
    const bottom = ramp(depth);
    const top =
      eventsRef.current[0]?.seq > floor.current + 1n ? 1 : ramp(el.scrollTop);
    const topPull = Math.min(1, Math.max(0, tension.current) / 20);
    const bottomPull = tension.current > 0 ? 0.75 * pull : pull;
    // Content moves upwards as scrollTop increases. Extend its outgoing fade
    // during ordinary movement; elastic pulls produce a much longer veil.
    const topMotion = Math.max(0, scrollMotion.current);
    const bottomMotion = Math.max(0, -scrollMotion.current);
    bottomFade.style.setProperty(
      "--bottom-fade-height",
      `${inputHeight * (bottom + 0.8 * bottomMotion + 3.5 * bottomPull)}px`,
    );
    bottomFade.style.setProperty(
      "--bottom-fade-opacity",
      String(Math.max(bottom, pull)),
    );
    topFade.style.setProperty(
      "--top-fade-height",
      `${inputHeight * (0.45 * top + 0.8 * topMotion + 3.5 * topPull)}px`,
    );
    topFade.style.setProperty(
      "--top-fade-opacity",
      String(Math.max(top, topPull)),
    );
  }
  useEffect(
    () => () => {
      historyRequest.current?.abort();
    },
    [],
  );
  useEffect(() => {
    c.drafts.set(id, draft);
  }, [c, id, draft]);
  useEffect(() => feed.onEvent(background.receive), [feed, background.receive]);
  useEffect(
    () => feed.onReconnect(background.refresh),
    [feed, background.refresh],
  );
  async function loadHistory(direction: "older" | "newer", goLatest = false) {
    if (goLatest) pane.current?.dispatchEvent(new Event("scroll-jump"));
    if (historyRequest.current) {
      if (!goLatest) return;
      historyRequest.current.abort();
      historyRequest.current = null;
    }
    const old = feed.snapshot().events;
    if (!old.length) return;
    const first = old[0].seq,
      last = old.at(-1)!.seq;
    // The cache publishes on the next frame. Until the view has applied
    // the new edge and restored its anchor, a queued scroll or resize still
    // describes the previous page and must not prefetch another one.
    if (
      !goLatest &&
      (direction === "older"
        ? first !== firstSeq || first <= floor.current + 1n
        : last !== events.at(-1)?.seq || atLatest(old))
    )
      return;
    if (goLatest && atLatest(old)) {
      detached.current = false;
      setFollow(true);
      if (pane.current) pane.current.scrollTop = pane.current.scrollHeight;
      return;
    }
    const controller = new AbortController();
    historyRequest.current = controller;
    try {
      const page =
        (goLatest ? feed.latestPage() : undefined) ??
        (await history.page(
          goLatest
            ? { snapshotSeq: latestSeq.current }
            : direction === "older"
              ? { beforeSeq: first, snapshotSeq: latestSeq.current }
              : { afterSeq: last, snapshotSeq: latestSeq.current },
          controller.signal,
        ));
      if (controller.signal.aborted) return;
      rememberPage(page);
      const incoming = page.events;
      if (!incoming.length) {
        if (direction === "older") {
          floor.current = first - 1n;
          updateShadow();
        }
        return;
      }
      rememberMetadata(incoming);
      const next = goLatest
        ? incoming
        : mergeEvents(feed.snapshot().events, incoming, direction);
      detached.current = !atLatest(next);
      setEvents(next, direction);
      if (goLatest) setFollow(true);
    } catch (e) {
      if (!controller.signal.aborted)
        setError(t("Cannot load history: {error}", { error: String(e) }));
    } finally {
      if (historyRequest.current === controller) historyRequest.current = null;
    }
  }
  const transcript = useMemo(() => transcriptRows(events), [events]);
  const aux = useSessionAux(c, id);
  const s = current.data;
  // A session keeps its first mode without a record of it, so one that was opened
  // before it ran has it only in the resource.
  const permissionMode = followedMode || (s?.status?.permissionMode ?? "");
  const accountId = key(s?.account?.id);
  const subscribeAccount = useCallback(
    (changed: () => void) =>
      c.store.subscribe(
        accountId ? [c.store.rowKey("cxz.Account", accountId)] : [],
        changed,
      ),
    [c, accountId],
  );
  const accountRow = useSyncExternalStore(subscribeAccount, () =>
    c.store.row("cxz.Account", accountId),
  );
  const account = useMemo(
    () => accountRow && c.store.message<Account>("cxz.Account", accountRow),
    [c, accountRow],
  );
  const sessionProject =
    s?.project?.id &&
    projects.find((project) => key(project.id) === key(s.project!.id));
  const projectId = projectUUID(sessionProject) ?? "";
  const wake = sessionProject ? waker?.(sessionProject) : undefined;
  const taskProject = sessionProject || s?.project;
  const taskSource = useMemo(
    () =>
      taskProject
        ? {
            project: taskProject,
            session: s?.runtimeId || id,
            taskCatalog: c.taskCatalog,
          }
        : undefined,
    [taskProject, s?.runtimeId, id, c.taskCatalog],
  );
  const memorySessionId = s?.id.length ? key(s.id) : "";
  const memorySource = useMemo(
    () =>
      taskProject
        ? {
            project: taskProject,
            session: create(
              SessionRefSchema,
              s?.id.length ? { key: { case: "id", value: s.id } } : ref(id),
            ),
            memories: c.memories,
            cache: c.reads,
          }
        : undefined,
    [taskProject, memorySessionId, id, c.memories, c.reads],
  );
  const inputFiles = useMemo(() => {
    const run = s?.status?.runId;
    return {
      upload: run
        ? (file: File, signal: AbortSignal, progress?: UploadProgress) =>
            uploadFile(c, id, run, file, signal, progress)
        : undefined,
      secretFiles:
        projectId && run ? secretFiles(c, projectId, id, run) : undefined,
      downloadAttachment: projectId
        ? (path: string, signal: AbortSignal) =>
            containerDownload(c.projects, projectId, path, signal)
        : undefined,
    };
  }, [c, id, projectId, s?.status?.runId]);
  const lookupPaths = useCallback<LookupPaths>(
    async (path, signal) => {
      const entries = [];
      for await (const reply of c.projects.paths(
        { ref: projectRef(projectId), path },
        { signal, timeoutMs: 5000 },
      )) {
        entries.push(...reply.entries);
        if (entries.length >= 2048) break;
      }
      return entries.slice(0, 2048);
    },
    [c, projectId],
  );
  const completions = transcript.completions;
  // Summaries arrive on their own stream and are matched to the turn each one
  // names, not merged into the journal: they are not events.
  const summaries = useMemo(
    () => attachSummaries(transcript.events, aux),
    [transcript.events, aux],
  );
  const combined = useMemo(
    () =>
      [
        ...new Map([...events, ...metadata].map((e) => [e.seq, e])).values(),
      ].sort((a, b) => (a.seq < b.seq ? -1 : a.seq > b.seq ? 1 : 0)),
    [events, metadata],
  );
  const info = useMemo(() => sessionInfo(s, combined), [s, combined]);
  const catalog = useMemo(() => modelCatalog(s, combined), [s, combined]);
  // Model choices have a dedicated projection; avoid scanning the journal.
  useEffect(() => {
    const run = s?.status?.runId;
    if (!run || !events.length || catalog || catalogRun.current === run) return;
    catalogRun.current = run;
    const controller = new AbortController();
    void c.sessions
      .models({ ref: ref(id) }, { signal: controller.signal })
      .then((page) => {
        if (!controller.signal.aborted) rememberCatalog(page);
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setError(
            t("Cannot read model choices: {error}", { error: String(error) }),
          );
      });
    return () => controller.abort();
  }, [c, id, s?.status?.runId, events.length > 0]);
  useEffect(() => {
    if (!composerInput.current) return;
    const resize = new ResizeObserver(updateShadow);
    resize.observe(composerInput.current);
    return () => resize.disconnect();
  }, []);
  function rememberCatalog(page: SessionModelsReply) {
    if (!page.data.length) return;
    rememberMetadata([
      create(SessionEventSchema, {
        seq: page.catalogSeq,
        timeMs: page.catalogMs,
        runId: page.runId,
        kind: "models",
        payload: page.data,
      }),
    ]);
  }
  // Outside action(): asking changes nothing in the session, and marking the
  // conversation busy would close the menu that shows the answer.
  function refreshCatalog() {
    const runId = s?.status?.runId ?? "";
    return refreshModels(
      c.sessions,
      (listener) => feed.onEvent(listener),
      {
        ref: create(SessionRefSchema, ref(id)),
        runId,
        knownSeq: combined.reduce(
          (seq, e) =>
            e.kind === "models" && e.runId === runId && e.seq > seq
              ? e.seq
              : seq,
          0n,
        ),
      },
      rememberCatalog,
    );
  }
  async function changeSetting(kind: "model" | "effort", value: string) {
    if (!catalog || s?.status?.state !== "idle") {
      setError(
        t(
          !catalog
            ? "Provider choices not reported"
            : "Settings require an idle session",
        ),
      );
      return false;
    }
    return action(async (session) => {
      async function apply(name: "model" | "effort", choice: string) {
        const command = control(session);
        let afterSeq = latestSeq.current;
        const receipt = await c.sessions.send({
          ...command,
          text: `/${name} ${choice}`,
        });
        if (receipt.status === "accepted") return;
        if (receipt.status === "rejected")
          throw new Error(t("Provider rejected the setting"));
        const controller = new AbortController();
        const timeout = setTimeout(() => controller.abort(), 20000);
        try {
          while (!controller.signal.aborted) {
            const page = await c.sessions.history(
              { ref: ref(id), afterSeq },
              { signal: controller.signal },
            );
            rememberMetadata(page.events);
            for (const event of page.events) {
              if (event.requestId !== command.clientId) continue;
              if (event.kind === "setting" && event.text === name) return;
              if (
                event.kind === "setting_status" &&
                event.text.startsWith("rejected")
              )
                throw new Error(event.text);
              if (
                event.kind === "receipt" &&
                payload(event).status === "rejected"
              )
                throw new Error(t("Provider rejected the setting"));
            }
            afterSeq = page.events.at(-1)?.seq ?? afterSeq;
            await new Promise((resolve) => setTimeout(resolve, 100));
          }
          throw new Error(t("Provider has not confirmed the setting"));
        } finally {
          clearTimeout(timeout);
        }
      }
      // The runtime requires clearing an explicit effort before changing models.
      if (kind === "model" && catalog.effort) await apply("effort", "default");
      await apply(kind, value);
    });
  }
  async function action(
    fn: (s: Session) => Promise<unknown>,
    describeFailure?: (error: unknown) => string,
  ) {
    if (lock.current || !s) return false;
    lock.current = true;
    setBusy(true);
    setError("");
    setLoginAccount("");
    try {
      await fn(s);
      return true;
    } catch (e) {
      const account = requiredCentralLogin(e);
      if (account) {
        setLoginAccount(account);
        return false;
      }
      setError(
        describeFailure?.(e) ??
          (isAPIError(e, c.errors)
            ? t(
                "The result may be unknown after a disconnect; inspect the conversation before retrying.",
              )
            : t(
                "{error}. The result may be unknown after a disconnect; inspect the conversation before retrying.",
                { error: String(e) },
              )),
      );
      return false;
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const openAccount = () =>
    void navigate(accountLocation(account?.alias || s?.account?.alias || ""));
  async function openSessionLogin(run: string) {
    const stopped = await prepareSessionLogin(
      c.sessions,
      create(SessionRefSchema, ref(id)),
      run,
    );
    c.store.apply("cxz.Session", [{ key: stopped.id, value: stopped }]);
    const account = stopped.account?.alias ?? "";
    const loginProject = projectUUID(stopped.project) || projectId;
    if (
      stopped.agent !== "claude" ||
      !account ||
      !loginProject ||
      !stopped.clientId
    )
      throw new Error(t("Session login is unavailable."));
    if (!mounted.current) return;
    let canceled = false;
    openCard({
      title: () => t("Claude account login"),
      onClose: () => {
        canceled = true;
      },
      content: (close) => (
        <LoginPanel
          c={c}
          target={{ account, project: loginProject, key: stopped.clientId }}
          complete={() => {
            if (canceled || !mounted.current) return;
            canceled = true;
            close();
            void action(async () => {
              const updated = await manageSession(
                c.sessions,
                create(SessionRefSchema, ref(id)),
                "resume",
                run,
              );
              c.store.apply("cxz.Session", [
                { key: updated.id, value: updated },
              ]);
            });
          }}
          cancel={() => {
            canceled = true;
            close();
          }}
        />
      ),
    });
  }
  async function applySessionOperation(
    session: Session,
    operation: SessionOperation,
    run: string,
  ) {
    const sessionRef = create(SessionRefSchema, ref(id));
    try {
      const updated = await manageSession(
        c.sessions,
        sessionRef,
        operation,
        run,
      );
      c.store.apply("cxz.Session", [{ key: updated.id, value: updated }]);
    } catch (error) {
      if (
        !mounted.current ||
        operation === "stop" ||
        session.agent !== "claude" ||
        !(error instanceof ConnectError) ||
        error.code !== Code.FailedPrecondition
      )
        throw error;
      const bound = await sessionLoginSnapshot(c.sessions, sessionRef, run);
      if (
        !requiredSessionLogin(error, bound.account?.alias ?? "", bound.clientId)
      )
        throw error;
      await openSessionLogin(run);
    }
  }
  function manage(operation: SessionOperation, run: string) {
    return action(
      (session) => applySessionOperation(session, operation, run),
      operation === "resume" && !run ? String : undefined,
    );
  }
  const startCreatedSession = useEffectEvent(() => {
    const status = s?.status;
    if (!status || busy || !c.pendingSessionStarts.delete(id)) return;
    if (status.state === "created" && !status.runId) void manage("resume", "");
  });
  useEffect(() => {
    startCreatedSession();
  }, [busy, c, id, s]);

  const needsLogin =
    s?.agent === "claude" &&
    authenticationRequired(metadata, s.status?.runId ?? "");
  const accountLogin = keepsToken(account ?? s?.account);
  const startLabel = sessionStartLabel(s);
  const forkRequest = useRef<ForkRequest | undefined>(undefined);
  // Where the child went, kept until the dialog has finished closing: going
  // there at once would unmount the dialog mid-exit, and the conversation the
  // dialog belongs to with it.
  const forked = useRef<{ child: Session; from: string } | undefined>(
    undefined,
  );
  async function forkConversation(target: ForkTarget) {
    const session = s;
    if (!session) return;
    const run = session.status?.runId ?? "";
    // A retry after a fork whose outcome is unknown must be the same request,
    // or an arrived child is forked a second time. What was asked for is part
    // of the request, so changing an answer and retrying asks anew.
    const signature = JSON.stringify([
      target.project,
      target.account,
      target.name,
      target.alias,
    ]);
    const previous = forkRequest.current;
    const attempt =
      previous?.source === id &&
      previous.run === run &&
      previous.signature === signature
        ? previous
        : { source: id, run, signature, clientId: crypto.randomUUID() };
    forkRequest.current = attempt;
    let child;
    try {
      child = await c.sessions.fork(
        {
          ref: ref(attempt.source),
          runId: attempt.run,
          clientId: attempt.clientId,
          // A project of its own needs the account to use there, so the two are
          // sent together or not at all; neither means the parent's.
          ...(target.project
            ? {
                project: projectRef(target.project),
                account: accountRef(target.account),
              }
            : {}),
          name: target.name,
          alias: target.alias,
        },
        // Longer than the server gives the copy (sessionfork.Deadline), so
        // that a fork which fails says why.
        { timeoutMs: 210000 },
      );
    } catch (error) {
      throw new Error(forkFailure(error));
    }
    c.store.apply("cxz.Session", [{ key: child.id, value: child }]);
    forkRequest.current = undefined;
    forked.current = { child, from: router.state.location.pathname };
  }
  function closeFork() {
    setForkOpen(false);
    const done = forked.current;
    forked.current = undefined;
    if (!done || !mounted.current) return;
    if (router.state.location.pathname === done.from)
      void navigate(sessionLocation(done.child));
  }
  async function switchAccount(alias: string) {
    return action(async (session) => {
      const sessionRef = create(SessionRefSchema, ref(id));
      const restart = isSessionRunning(session);
      if (restart)
        await applySessionOperation(
          session,
          "stop",
          session.status?.runId ?? "",
        );
      const updated = await c.sessions.switchAccount(
        { ref: sessionRef, account: accountRef(alias) },
        { timeoutMs: 60000 },
      );
      c.store.apply("cxz.Session", [{ key: updated.id, value: updated }]);
      if (restart) {
        try {
          await applySessionOperation(
            updated,
            "resume",
            updated.status?.runId ?? "",
          );
        } catch (error) {
          if (requiredCentralLogin(error)) throw error;
          setError(
            t("Account changed. Could not start the session. {error}", {
              error:
                error instanceof ConnectError
                  ? error.rawMessage
                  : String(error),
            }),
          );
        }
      }
    });
  }
  function control(s: Session) {
    return {
      ref: ref(id),
      runId: s.status?.runId,
      clientId: crypto.randomUUID(),
    };
  }
  const backgroundButton = useRef<HTMLButtonElement>(null);
  function localOpen(kind: "memory" | "usage" | "background" | "aux") {
    if (kind === "memory")
      openCard({
        title: "Shared memory",
        content: () => (
          <MemoryLibrary c={c} project={projectId} sessions={s ? [s] : []} />
        ),
      });
    if (kind === "usage")
      openCard({
        title: "Conversation usage",
        content: () => <UsageReport c={c} session={id} />,
      });
    if (kind === "background") backgroundButton.current?.click();
    if (kind === "aux")
      openCard({
        title: "Auxiliary AI",
        content: () => (
          <AuxiliaryControls
            c={c}
            session={id}
            insert={(text) => {
              setDraft(text);
              c.drafts.set(id, text);
            }}
          />
        ),
      });
  }
  function openSecret(command = false, range?: { start: number; end: number }) {
    if (!s?.status?.runId || !projectId) return;
    const base = command ? "" : draft;
    const textarea =
      composerInput.current?.querySelector<HTMLTextAreaElement>("textarea");
    const start = command
      ? 0
      : (range?.start ?? textarea?.selectionStart ?? base.length);
    const end = command ? 0 : (range?.end ?? textarea?.selectionEnd ?? start);
    const run = s.status.runId;
    openCard({
      title: "Secret",
      content: (close) => (
        <SecretInput
          c={c}
          project={projectId}
          session={id}
          run={run}
          close={close}
          insert={(chip) => {
            if ((c.drafts.get(id) ?? "") !== base)
              throw new Error(
                "Draft changed. Close this card and insert the secret again.",
              );
            c.pastes.set(chip.token, chip);
            const next = base.slice(0, start) + chip.token + base.slice(end);
            setDraft(next);
            c.drafts.set(id, next);
          }}
        />
      ),
    });
  }
  async function send(e: React.FormEvent) {
    e.preventDefault();
    if (!draft.trim() || !s?.status?.runId) return;
    if (!attachmentsReady(draft, c.pastes)) {
      setError(t("Wait for uploads to finish, or remove the failed chip."));
      return;
    }
    const sent = draft;
    if (sent.trim() === "/@redact") {
      setDraft("");
      c.drafts.set(id, "");
      openSecret(true);
      return;
    }
    const clearCommand = () => {
      if (c.drafts.get(id) === sent) c.drafts.set(id, "");
      setDraft((old) => (old === sent ? "" : old));
    };
    const localCommands: Record<string, () => void> = {
      "/memory": () => localOpen("memory"),
      "/usage": () => localOpen("usage"),
      "/background": () => localOpen("background"),
      "/aux": () => localOpen("aux"),
    };
    if (localCommands[sent.trim()]) {
      clearCommand();
      localCommands[sent.trim()]();
      return;
    }
    let downloadPath: string | undefined;
    try {
      downloadPath = downloadArgument(sent);
    } catch (error) {
      setError(String(error));
      return;
    }
    if (downloadPath !== undefined) {
      if (lock.current) return;
      if (!projectId) {
        setError(t("Project workspace unavailable"));
        return;
      }
      const controller = new AbortController();
      downloadRequest.current = controller;
      lock.current = true;
      setSending(true);
      setBusy(true);
      setError("");
      try {
        const blob = await containerDownload(
          c.projects,
          projectId,
          downloadPath,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        saveContainerDownload(blob, downloadPath);
        clearCommand();
      } catch (error) {
        if (!controller.signal.aborted) setError(String(error));
      } finally {
        downloadRequest.current = null;
        lock.current = false;
        setSending(false);
        setBusy(false);
      }
      return;
    }
    const setting = /^\/(model|effort)(?:[ \t]+(\S+))?[ \t]*$/.exec(sent);
    if (setting) {
      const kind = setting[1] as "model" | "effort";
      if (!setting[2]) {
        const trigger = document.querySelector<HTMLButtonElement>(
          `.${kind}-field .setting-trigger`,
        );
        if (trigger && !trigger.disabled) {
          clearCommand();
          trigger.click();
        } else setError(t("Settings require an idle session"));
      } else if (!lock.current) {
        setSending(true);
        try {
          if (await changeSetting(kind, setting[2])) clearCommand();
        } finally {
          setSending(false);
        }
      }
      return;
    }
    await action(async (s) => {
      if (
        pasteRanges(sent, c.pastes).some(
          ({ paste }) =>
            paste.secret &&
            (paste.secret.session !== id ||
              paste.secret.run !== s.status?.runId),
        )
      )
        throw new Error(
          "Secret belongs to an earlier run. Remove the chip and insert it again.",
        );
      const text = composerPrompt(sent, c.pastes);
      const motion = sendMotion.prepare(text, latestSeq.current);
      try {
        setSending(true);
        try {
          const receipt = await c.sessions.send({ ...control(s), text });
          if (receipt.status === "rejected")
            throw new Error(t("Provider rejected the input"));
          if (receipt.status === "queued") {
            setQueued(text);
            clearCommand();
            if (motion) sendMotion.cancel(motion);
            return;
          }
          if (receipt.status === "delivery_unknown") {
            // The journal already shows it as sent, which is not proof that
            // the agent has it. Whether to send it again is the person's call.
            setError(t(deliveryUnknown));
            if (motion) sendMotion.cancel(motion);
            return;
          }
        } finally {
          setSending(false);
        }
        // A session switch can unmount this view during the decorative departure.
        if (c.drafts.get(id) === sent) c.drafts.set(id, "");
        await sendMotion.depart(motion);
        setDraft((old) => (old === sent ? "" : old));
        if (detached.current) await loadHistory("newer", true);
        pane.current?.dispatchEvent(
          new CustomEvent("scroll-jump", { detail: "send" }),
        );
        followRef.current = true;
        setFollow(true);
        if (pane.current) pane.current.scrollTop = pane.current.scrollHeight;
        sendMotion.enter(motion);
      } catch (error) {
        if (motion) sendMotion.cancel(motion);
        throw error;
      }
    });
  }
  async function reply(e: SessionEvent, allow: boolean, answersJson = "") {
    await action(async () => {
      const afterSeq = latestSeq.current;
      const receipt = await c.sessions.reply({
        ref: ref(id),
        runId: e.runId,
        clientId: crypto.randomUUID(),
        requestId: e.requestId,
        allow,
        answersJson,
      });
      if (receipt.status === "delivery_unknown") {
        setError(t(deliveryUnknown));
        // The journal says whether the request still waits. Without an answer
        // it stays shown until the event stream says so.
        const page = await history
          .nativePage(afterSeq, AbortSignal.timeout(10_000))
          .catch(() => undefined);
        const own = page?.events.filter(
          (p) => p.requestId === e.requestId && p.runId === e.runId,
        );
        if (own) setPending((old) => pendingAfter(old, own));
        return;
      }
      c.questionDrafts.delete(id, e);
      setPending((old) =>
        old.filter((p) => p.requestId !== e.requestId || p.runId !== e.runId),
      );
    });
  }
  return (
    <main
      ref={conversationArea}
      className="conversation"
      aria-description={`${s?.status?.state ?? ""} · ${translateKnown(status)}`}
    >
      <SessionSearch
        source={eventListSource(transcript.events)}
        onMatchesChange={setSearchMatches}
        area={conversationArea}
        jump={(seq, inset, matchVisible) => {
          // Results belong only to the loaded window. An evicted message must
          // not turn local search into a history request.
          if (eventsRef.current.some((event) => event.seq.toString() === seq))
            return showPrompt(seq, inset, matchVisible);
        }}
        restoreFocus={() =>
          composerInput.current
            ?.querySelector<HTMLTextAreaElement>("textarea")
            ?.focus({ preventScroll: true })
        }
      />
      <Transcript
        taskSource={taskSource}
        memorySource={memorySource}
        searchMatches={searchMatches}
        loading={
          initialLoad &&
          (wake ? (
            <ConversationAsleep wake={wake} />
          ) : (
            <ConversationLoading {...initialLoad} />
          ))
        }
        viewportCache={feed.viewport}
        pane={pane}
        source={eventListSource(transcript.events)}
        workHistory={{
          hasOlder: firstSeq !== undefined && firstSeq > floor.current + 1n,
          loadOlder: () => loadHistory("older"),
        }}
        follow={followRef}
        precedingPrompt={
          firstSeq !== undefined &&
          precedingPrompt &&
          precedingPrompt.before <= firstSeq &&
          firstSeq <= precedingPrompt.through
            ? precedingPrompt.event
            : undefined
        }
        jumpTarget={jumpTarget}
        jumpInset={jumpInset.current}
        onPromptJump={(seq) => void showPrompt(seq)}
        onJumped={() => setJumpTarget(undefined)}
        onNavigate={() => {
          followRef.current = false;
          setFollow(false);
        }}
        render={(e) => (
          <EventView
            source={eventSource(e)}
            agent={s?.agent ?? ""}
            completion={completions.get(e.seq.toString())}
            summary={summaries.get(e.seq.toString())}
            activitySource={snapshotSource(transcript.activities.get(e.seq))}
            loadDetails={loadDetails}
          />
        )}
        notice={
          gap && (
            <p className="muted history-note">
              {t("Earlier history is no longer available.")}
            </p>
          )
        }
        onReadingMove={(delta) => {
          if (followRef.current || latestTravel.current.shown) return;
          const travel = latestTravel.current;
          // Reveal after deliberate upward reading. Once shown, keep the jump
          // available through direction changes until bottom-follow resets it.
          travel.distance = Math.max(0, travel.distance - delta);
          if (travel.distance < 96) return;
          travel.shown = true;
          travel.distance = 0;
          setLatestShown(true);
        }}
        onTension={(stretch) => {
          tension.current = stretch;
          updateShadow();
        }}
        onMotion={(motion) => {
          scrollMotion.current = motion;
          updateShadow();
        }}
        older={() => void loadHistory("older")}
        newer={() => void loadHistory("newer")}
        onScroll={(reading) => {
          const el = pane.current!;
          updateShadow();
          const next = !reading && !detached.current && atScrollBottom(el);
          followRef.current = next;
          setFollow(next);
        }}
      />
      <FloatingCardHost>
        {visibleApprovals.filter(isQuestionEvent).map((e) => (
          <QuestionCard
            key={`${e.runId}:${e.requestId}`}
            e={e}
            agent={s?.agent ?? ""}
            drafts={c.questionDrafts}
            session={id}
            pastes={c.pastes}
            {...inputFiles}
            busy={busy}
            reply={reply}
          />
        ))}
      </FloatingCardHost>
      {!!(error || current.error) && (
        <ErrorNotice
          local
          className={`error ${errorStyles.error} ${errorStyles.notice}`}
          error={error || String(current.error)}
        />
      )}
      {loginAccount && (
        <div
          className={`error ${errorStyles.error} ${errorStyles.notice} ${errorStyles.action}`}
          role="alert"
        >
          {centralLoginMessage(loginAccount)}
          <Button
            type="button"
            onClick={() => void navigate(accountLocation(loginAccount))}
          >
            {t("Open account")}
          </Button>
        </div>
      )}
      {needsLogin && (
        // `error` is what `.conversation > .error` lays out against the
        // conversation's own width. Without it this notice is a flex child of
        // the whole pane and runs the full width of the window, which is how it
        // read: an error about one session addressing the entire screen.
        <div
          className={`error ${errorStyles.error} ${errorStyles.notice} ${errorStyles.action}`}
          role="status"
        >
          {accountLogin
            ? t(
                "Claude refused the login of account {account}. Log in again on its account page, then restart this session.",
                { account: account?.alias || s?.account?.alias || "" },
              )
            : t(
                "Claude account authentication expired. Log in again to resume this session.",
              )}
          <Button
            type="button"
            disabled={
              accountLogin
                ? false
                : busy ||
                  !["idle", "stopped", "failed", "interrupted"].includes(
                    s?.status?.state ?? "",
                  )
            }
            onClick={() =>
              accountLogin
                ? openAccount()
                : void action((session) =>
                    openSessionLogin(session.status?.runId ?? ""),
                  )
            }
          >
            {accountLogin ? t("Open account") : t("Log in again")}
          </Button>
        </div>
      )}
      <ConversationComposer
        autoFocus
        initialSelection={c.drafts.selection(id)}
        onSelectionChange={(selection) => c.drafts.setSelection(id, selection)}
        mentions={
          s
            ? {
                current: s,
                sessions: workspaceContext?.sessions ?? [],
                redact: (start, end) => openSecret(false, { start, end }),
              }
            : undefined
        }
        formRef={composer}
        inputRef={composerInput}
        draft={draft}
        onDraftAssetsChange={() => c.drafts.persist(id)}
        {...inputFiles}
        pastes={c.pastes}
        onChange={setDraft}
        onSubmit={send}
        commands={sessionCommands(s?.agent ?? "", catalog)}
        lookupPaths={projectId ? lookupPaths : undefined}
        workspace={sessionProject?.status?.remoteWorkspace}
        canSend={!busy && !!s?.status?.runId && !!draft.trim()}
        start={
          startLabel && {
            label: startLabel,
            run: () => manage("resume", s?.status?.runId ?? ""),
          }
        }
        queued={
          <QueuedMessage
            text={queued}
            busy={busy}
            canRecall={!draft.trim()}
            recall={() =>
              void action(async (session) => {
                const text = queued;
                await c.sessions.send({ ...control(session), cancel: true });
                setQueued("");
                setDraft(text);
                c.drafts.set(id, text);
              })
            }
            cancel={() =>
              void action(async (session) => {
                await c.sessions.send({ ...control(session), cancel: true });
                setQueued("");
              })
            }
          />
        }
        sending={sending}
        busy={busy}
        turn={turn}
        backgroundJobs={background.count}
        backgroundButtonRef={backgroundButton}
        backgroundReport={
          <BackgroundReport
            c={c}
            session={s?.id}
            run={turn.runId || s?.status?.runId || ""}
            available={backgroundEnabled}
            presentation="menu"
          />
        }
        working={turn.active && ["working", "running"].includes(executionState)}
        interrupt={() =>
          void action(async (session) => {
            const receipt = await c.sessions.interrupt({
              ...control(session),
              runId: turn.runId,
            });
            if (receipt.status === "rejected")
              throw new Error(t("Provider rejected the interrupt"));
            if (receipt.status === "delivery_unknown")
              setError(t(deliveryUnknown));
          })
        }
        latestVisible={!follow && latestShown}
        onLatest={() => void loadHistory("newer", true)}
        approvalSummary={<ApprovalSummary requests={permissionRequests} />}
        approvals={
          <ApprovalControls
            requests={permissionRequests}
            busy={busy}
            reply={reply}
          />
        }
        menu={(pick) => (
          <SessionMenu
            session={s && { ...s, project: sessionProject ?? s.project }}
            terminal={{
              visible: terminalVisible,
              available: !!s?.project?.id.length,
              toggle: () => showTerminal(!terminalVisibleRef.current),
            }}
            busy={busy}
            fork={() => setForkOpen(true)}
            permission={{
              mode: permissionMode,
              open: () => setPermissionDialog(true),
            }}
            tools={[
              {
                label: "Insert secret",
                icon: <Icon name="hide" />,
                disabled: !s?.status?.runId || !projectId || busy,
                run: () => openSecret(),
              },
              {
                label: "Shared memory",
                icon: <Icon name="memory" />,
                run: () => localOpen("memory"),
              },
              {
                label: "Auxiliary AI",
                icon: <Icon name="auxiliary" />,
                run: () => localOpen("aux"),
              },
              {
                label: t("Change account"),
                icon: <Icon name="switch-account" />,
                disabled:
                  busy ||
                  !s?.account ||
                  !!s.status?.pending.length ||
                  !!s.status?.queued,
                run: () => setAccountDialog(true),
              },
              ...(s?.agent === "claude"
                ? [
                    {
                      label: "Log in",
                      icon: <Icon name="accounts" />,
                      disabled:
                        !accountLogin &&
                        (busy ||
                          ![
                            "idle",
                            "stopped",
                            "failed",
                            "interrupted",
                          ].includes(s.status?.state ?? "")),
                      run: () =>
                        accountLogin
                          ? openAccount()
                          : void action((session) =>
                              openSessionLogin(session.status?.runId ?? ""),
                            ),
                    },
                  ]
                : []),
            ]}
            upload={pick}
            erase={(target) => {
              const location = router.state.location.href;
              return action(async () => {
                await performSessionControl(c, target, "erase");
                if (router.state.location.href === location)
                  await navigate(resourceLocation("sessions"));
              });
            }}
            manage={manage}
          />
        )}
      >
        <ModelSettings
          session={s}
          account={account}
          info={info}
          catalog={catalog}
          busy={busy}
          change={(kind, value) => void changeSetting(kind, value)}
          refresh={s?.status?.runId ? refreshCatalog : undefined}
        />
        <UsageInfo info={info} agent={s?.agent ?? ""} />
      </ConversationComposer>
      {forkOpen && s && (
        <SessionFork
          c={c}
          connections={connections}
          projects={projects}
          parentProject={projectId}
          agent={s.agent}
          fork={forkConversation}
          close={closeFork}
        />
      )}
      {accountDialog && s && (
        <SessionAccountDialog
          c={c}
          session={s}
          account={account}
          switchAccount={switchAccount}
          close={() => setAccountDialog(false)}
        />
      )}
      {permissionDialog && s && (
        <SessionPermissionDialog
          mode={permissionMode}
          available={canChangePermission(
            s.status?.runId ?? "",
            executionState || (s.status?.state ?? ""),
          )}
          change={(mode) =>
            action((session) =>
              changePermission(
                c.sessions,
                create(SessionRefSchema, ref(id)),
                session.status?.runId ?? "",
                mode,
              ),
            )
          }
          close={() => setPermissionDialog(false)}
        />
      )}
      {terminalActivated && !!s?.project?.id.length && (
        <WorkspaceTerminal
          c={c}
          projectId={s.project.id}
          visible={terminalVisible}
          hide={() => showTerminal(false)}
        />
      )}
    </main>
  );
}
