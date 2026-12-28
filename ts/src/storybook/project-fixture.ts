import { key } from "@lesomnus/payday/store";
import { projectFixtureId, matchesProject } from "./project-id";
import { projectId } from "#src/shared/api/project-id.ts";
import { clone, create, isFieldSet, toBinary } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { BinaryWriter, WireType } from "@bufbuild/protobuf/wire";
import { ProjectSchema, ContainerState } from "#gen/cxz/project_pb";
import {
  ProjectService,
  ProjectPatchRequestSchema,
  ProjectResourcesSchema,
  ProjectResourcesApply,
  ProjectResourcesState,
  ProjectResourceSource,
  ProjectResourceValueSchema,
} from "#gen/cxz/project_svc_pb";
import { SessionSchema, SessionEventSchema } from "#gen/cxz/session_pb";
import { AccountService } from "#gen/cxz/account_svc_pb";
import { InstallationService } from "#gen/cxz/installation_pb";
import { AuthBindingService } from "#gen/cxz/auth_binding_svc_pb";
import { Connection } from "#src/shared/api/connection.ts";
import {
  SessionService,
  SessionPatchRequestSchema,
  SessionNotificationSchema,
  SessionStorageReplySchema,
} from "#gen/cxz/session_svc_pb";
import { NotificationService } from "#gen/cxz/payday/notification_pb";

export function projectFixture(
  unavailable = false,
  stopped = false,
  sessionCount = 2,
  failure:
    | ""
    | "control"
    | "erase"
    | "trust"
    | "project-control"
    | "refresh" = "",
  refreshDelayMs = 0,
  projectBackend = "docker",
  resourcesState = ProjectResourcesState.DIFFERS,
  resourcesDetail = "",
) {
  const now = Date.now();
  const projects = ["Web workspace", "API workspace"].map((name, i) =>
    create(ProjectSchema, {
      id: projectFixtureId(i + 1),
      alias: i ? "api" : "web",
      name,
      dateErased: i ? timestampFromDate(new Date(now - 1000)) : undefined,
      workspace: "/host/workspace",
      config: ".devcontainer/devcontainer.json",
      desc: i
        ? "Backend services and API contracts"
        : "Frontend and design system",
      status: {
        containerState: stopped
          ? ContainerState.STOPPED
          : ContainerState.RUNNING,
        remoteWorkspace: "/workspace",
        remoteUser: "developer",
        containerId: `container-${i + 1}`,
        containerName: `cxz-012345abcdef-${i ? "fedcba987654321001234567" : "0123456789abcdef01234567"}-dev-1`,
        provisionState: "ready",
        error: unavailable ? "Workspace is unavailable" : "",
      },
      dateCreated: timestampFromDate(new Date(now - 86400000)),
      dateUpdated: timestampFromDate(new Date(now - 60000)),
    }),
  );
  // A pod made before the project was given more memory than the installation
  // does, with one template of the installation's.
  const resources = create(ProjectResourcesSchema, {
    state: stopped ? ProjectResourcesState.NO_POD : resourcesState,
    detail: resourcesDetail,
    apply: ProjectResourcesApply.NONE,
    requests: {
      inherited: true,
      installation: { cpu: "500m", memory: "1Gi" },
      effective: {
        cpu: { value: "500m", source: ProjectResourceSource.INSTALLATION },
        memory: {
          value: "2Gi",
          source: ProjectResourceSource.POD_TEMPLATE,
          template: "PodTemplate size",
        },
      },
      running: stopped ? {} : { cpu: "500m", memory: "2Gi" },
    },
    limits: {
      project: { memory: "8Gi" },
      installation: { memory: "4Gi" },
      effective: {
        memory: { value: "8Gi", source: ProjectResourceSource.PROJECT },
      },
      running: stopped ? {} : { cpu: "2", memory: "4Gi" },
      clusterSet: stopped ? [] : ["cpu"],
    },
  });
  // The node gives a pod what it asks for by the second look.
  let looks = 0;
  const given = () => {
    for (const list of ["requests", "limits"] as const) {
      const map = resources[list]!;
      map.running = Object.fromEntries(
        Object.entries(map.effective).map(([name, { value }]) => [name, value]),
      );
      map.clusterSet = [];
    }
    resources.state = ProjectResourcesState.IN_STEP;
    resources.apply = ProjectResourcesApply.NONE;
    resources.detail = "";
  };
  // A configuration that asks for something dangerous is refused until the
  // start says yes to it, the way internal/configtrust refuses it.
  const refuse = (request: { trustConfig: boolean }) => {
    if (failure === "trust" && !request.trustConfig) {
      const error = new ConnectError(
        [
          "devcontainer configuration requires explicit trust:",
          'configuration "/host/workspace/.devcontainer/docker-compose.yaml":  - "/services/dev/privileged": privileged container requested',
          "inspect these settings and explicitly pass --trust-config if trusted (configuration values omitted)",
        ].join("\n"),
        Code.FailedPrecondition,
      );
      error.details = [
        {
          type: "google.rpc.ErrorInfo",
          value: new BinaryWriter()
            .tag(1, WireType.LengthDelimited)
            .string("TRUST_REQUIRED")
            .tag(2, WireType.LengthDelimited)
            .string("cxz.config")
            .tag(3, WireType.LengthDelimited)
            .bytes(
              new BinaryWriter()
                .tag(1, WireType.LengthDelimited)
                .string("classes")
                .tag(2, WireType.LengthDelimited)
                .string("privilege")
                .finish(),
            )
            .finish(),
        },
      ];
      throw error;
    }
  };
  const event = (seq: number, kind: string, text: string, payload?: unknown) =>
    create(SessionEventSchema, {
      runId: "current-run",
      seq: BigInt(seq),
      kind,
      text,
      timeMs: BigInt(now - (10 - seq) * 60000),
      payload: payload
        ? new TextEncoder().encode(JSON.stringify(payload))
        : undefined,
    });
  const sessions = projects.flatMap((project) =>
    Array.from(
      { length: sessionCount },
      (_, index) =>
        ["Plan the next release", "Review changes"][index] ??
        `Session ${index + 1}`,
    ).map((name, index) =>
      create(SessionSchema, {
        id: Uint8Array.from({ length: 16 }, (_, i) =>
          i === 0 ? project.id[0]! : i === 15 ? index + 1 : 0,
        ),
        runtimeId: `${project.alias}-${index}`,
        alias: index > 1 ? `session-${index + 1}` : index ? "elm" : "oak",
        name,
        project,
        agent: index ? "claude" : "codex",
        model: "creation-model",
        account: { id: new Uint8Array([11]) },
        dateCreated: timestampFromDate(new Date(now - 3600000)),
        dateUpdated: timestampFromDate(new Date(now - 60000)),
        status: {
          state: stopped ? "stopped" : index ? "idle" : "waiting_input",
          runId: "current-run",
          lastSeq: 9n,
          vendorId: "provider-session",
          pending:
            index || stopped
              ? []
              : [
                  event(9, "approval", "item/tool/requestUserInput", {
                    params: {
                      questions: [
                        {
                          id: "plan",
                          question: "Which release should we prepare?",
                          options: [],
                        },
                      ],
                    },
                  }),
                ],
        },
      }),
    ),
  );
  const calls: {
    method: string;
    project?: string;
    session?: string;
    dryRun?: boolean;
    config?: string;
    confirmed?: boolean;
    signal: AbortSignal;
  }[] = [];
  const activityTimes = new Map(
    sessions.map((s, i) => [s.runtimeId, now - (i + 1) * 60000]),
  );
  const notifications: { runtimeId: string; kind: string }[] = [];
  const listeners = new Set<() => void>();
  const publish = () => listeners.forEach((listener) => listener());
  let run = 0;
  const transport = createRouterTransport((router) => {
    router.service(NotificationService, {
      read: () => ({
        readerId: new Uint8Array([16]),
        items: notifications.map((n, i) => ({
          notification: {
            id: new Uint8Array([i + 1]),
            kind: n.kind,
            payload: {
              typeUrl: "type.googleapis.com/cxz.SessionNotification",
              value: toBinary(
                SessionNotificationSchema,
                create(SessionNotificationSchema, {
                  runtimeId: n.runtimeId,
                  generation: "current-run",
                  seq: 9n,
                }),
              ),
            },
          },
        })),
      }),
      async *listen(_request, context) {
        yield {
          event: { case: "ready", value: { readerId: new Uint8Array([16]) } },
        };
        await new Promise<void>((resolve) => {
          if (context.signal.aborted) resolve();
          else
            context.signal.addEventListener("abort", () => resolve(), {
              once: true,
            });
        });
      },
    });
    router.service(AccountService, {
      list: (_request, context) => {
        calls.push({ method: "accounts", signal: context.signal });
        return {
          items: [
            {
              id: new Uint8Array([11]),
              alias: "work",
              name: "Work account",
              agent: "codex",
            },
          ],
        };
      },
    });
    router.service(InstallationService, {
      version: () => ({ projectBackend }),
      repositoryInstructions: () => ({}),
      inspectRepository: () => ({ state: "off" }),
      // The list internal/workspace answers with for a Compose devcontainer.
      renderDevcontainer: (request) => {
        const project = projects.find((p) => projectId(p) === request.handle);
        if (!project)
          throw new ConnectError("project not found", Code.NotFound);
        const file = (
          name: string,
          source: string,
          role: string,
          text: string,
        ) => ({ name, source, role, data: new TextEncoder().encode(text) });
        const state = `/state/projects/${projectId(project)}`;
        const config = project.config || ".devcontainer/devcontainer.json";
        return {
          project: projectId(project),
          name: project.name,
          workspace: project.workspace,
          files: [
            file(
              "devcontainer.json",
              `${state}/devcontainer.json`,
              "what cxz passed to the devcontainer CLI: the project's own configuration plus cxz's environment, mounts and startup hook",
              '{\n  "service": "dev",\n  "dockerComposeFile": ["docker-compose.yaml", "compose.json"]\n}\n',
            ),
            file(
              "source/devcontainer.json",
              `${project.workspace}/${config}`,
              "the project's own configuration, as discovery finds it now",
              '{\n  "service": "dev",\n  "dockerComposeFile": "docker-compose.yaml"\n}\n',
            ),
            file(
              "compose/01-docker-compose.yaml",
              `${project.workspace}/.devcontainer/docker-compose.yaml`,
              "a Compose file from the project's devcontainer",
              "services:\n  dev:\n    image: node:24\n",
            ),
            file(
              "compose/resolved.yaml",
              "docker compose config",
              "the merge of the files above, as Compose resolves it: the values that actually take effect",
              "name: cxz-web\nservices:\n  dev:\n    image: node:24\n    environment:\n      CXZ_STATE: /cxz/state\n",
            ),
          ],
        };
      },
    });
    router.service(ProjectService, {
      async *paths(request) {
        const entry = (name: string, directory = false) => ({
          name,
          directory,
        });
        const entries = {
          "/workspace/": [entry(".devcontainer", true), entry("README.md")],
          "/workspace/.devcontainer/": [
            entry("devcontainer.json"),
            entry("docker-compose.yaml"),
            entry("gpu", true),
            entry("scripts", true),
          ],
          "/workspace/.devcontainer/gpu/": [entry("devcontainer.json")],
          "/workspace/.devcontainer/scripts/": [entry("setup.sh")],
        }[request.path];
        if (!entries)
          throw new ConnectError("directory not found", Code.NotFound);
        yield { entries };
      },
      resources: () => {
        if (
          resources.state === ProjectResourcesState.IN_PROGRESS &&
          ++looks > 1
        )
          given();
        return clone(ProjectResourcesSchema, resources);
      },
      setResources: (request) => {
        for (const list of ["requests", "limits"] as const) {
          const change = request[list];
          const map = resources[list]!;
          if (!change) continue;
          if (change.values.memory === "2GB")
            throw new ConnectError(
              `${list}.memory: "2GB" is not a Kubernetes quantity, such as 500m or 2Gi; leave memory out to set none`,
              Code.InvalidArgument,
            );
          map.inherited = change.inherit;
          map.project = change.values;
          for (const name of ["cpu", "memory"]) {
            if (map.effective[name]?.template) continue;
            const value = (change.inherit ? map.installation : map.project)[
              name
            ];
            if (value)
              map.effective[name] = create(ProjectResourceValueSchema, {
                value,
                source: change.inherit
                  ? ProjectResourceSource.INSTALLATION
                  : ProjectResourceSource.PROJECT,
              });
            else delete map.effective[name];
          }
        }
        const changed = !!request.requests || !!request.limits;
        if (request.apply === ProjectResourcesApply.NOW) given();
        else if (
          resources.state === ProjectResourcesState.DIFFERS &&
          (changed || request.apply === ProjectResourcesApply.IN_PLACE)
        ) {
          looks = 0;
          resources.state = ProjectResourcesState.IN_PROGRESS;
          resources.apply = ProjectResourcesApply.IN_PLACE;
        } else if (request.apply) resources.apply = request.apply;
        return clone(ProjectResourcesSchema, resources);
      },
      check: (request) => {
        refuse(request);
        return {};
      },
      start: (request, context) => {
        const index = projects.findIndex(
          (p) =>
            request.ref?.key.case === "id" &&
            p.id.every(
              (b, i) => b === (request.ref!.key.value as Uint8Array)[i],
            ),
        );
        if (index < 0)
          throw new ConnectError("Project not found", Code.NotFound);
        calls.push({
          method: request.trustConfig
            ? "project.start.trusted"
            : "project.start",
          project: projectId(projects[index]!),
          config: request.config,
          signal: context.signal,
        });
        refuse(request);
        const updated = clone(ProjectSchema, projects[index]!);
        if (request.config) updated.config = request.config;
        updated.status!.containerState = ContainerState.RUNNING;
        updated.status!.containerId ||= `container-${index + 1}`;
        updated.status!.containerName ||= `cxz-${updated.alias}-devcontainer`;
        updated.dateUpdated = timestampFromDate(new Date());
        projects[index] = updated;
        publish();
        return updated;
      },
      remove: (request, context) => {
        const index = projects.findIndex(
          (p) =>
            request.ref?.key.case === "id" &&
            key(p.id) === key(request.ref.key.value),
        );
        if (index < 0)
          throw new ConnectError("Project not found", Code.NotFound);
        calls.push({
          method: "project.remove",
          project: projectId(projects[index]!),
          signal: context.signal,
        });
        if (unavailable)
          throw new ConnectError(
            "Project remove is unavailable",
            Code.Unavailable,
          );
        const updated = clone(ProjectSchema, projects[index]!);
        updated.status!.containerState = ContainerState.ABSENT;
        updated.status!.containerId = "";
        updated.status!.containerName = "";
        updated.dateUpdated = timestampFromDate(new Date());
        projects[index] = updated;
        for (let i = 0; i < sessions.length; i++) {
          if (projectId(sessions[i]!.project) !== projectId(updated)) continue;
          const session = clone(SessionSchema, sessions[i]!);
          session.status!.state = "stopped";
          session.status!.pending = [];
          session.project = updated;
          sessions[i] = session;
        }
        publish();
        return updated;
      },
      stop: (request, context) => {
        const index = projects.findIndex(
          (p) =>
            request.ref?.key.case === "id" &&
            p.id.every(
              (b, i) => b === (request.ref!.key.value as Uint8Array)[i],
            ),
        );
        if (index < 0)
          throw new ConnectError("Project not found", Code.NotFound);
        calls.push({
          method: "project.stop",
          project: projectId(projects[index]!),
          signal: context.signal,
        });
        if (
          failure === "project-control" &&
          index === 1 &&
          calls.filter(
            (call) =>
              call.method === "project.stop" &&
              call.project === projectId(projects[index]!),
          ).length === 1
        )
          throw new ConnectError(
            "Simulated project action failure",
            Code.Unavailable,
          );
        if (unavailable)
          throw new ConnectError(
            "Project stop is unavailable",
            Code.Unavailable,
          );
        const updated = clone(ProjectSchema, projects[index]!);
        updated.status!.containerState = ContainerState.STOPPED;
        updated.dateUpdated = timestampFromDate(new Date());
        projects[index] = updated;
        for (let i = 0; i < sessions.length; i++) {
          if (projectId(sessions[i]!.project) !== projectId(updated)) continue;
          const session = clone(SessionSchema, sessions[i]!);
          session.status!.state = "stopped";
          session.status!.pending = [];
          session.project = updated;
          sessions[i] = session;
        }
        publish();
        return updated;
      },
      erase: (request, context) => {
        const index = projects.findIndex(
          (p) =>
            request.key.case === "id" &&
            p.id.every((b, i) => b === (request.key.value as Uint8Array)[i]),
        );
        if (index < 0)
          throw new ConnectError("Project not found", Code.NotFound);
        const project = clone(ProjectSchema, projects[index]!);
        calls.push({
          method: "project.erase",
          project: projectId(project),
          signal: context.signal,
        });
        if (unavailable)
          throw new ConnectError(
            "Project removal is unavailable",
            Code.Unavailable,
          );
        projects.splice(index, 1);
        for (let i = sessions.length - 1; i >= 0; i--)
          if (projectId(sessions[i]!.project) === projectId(project))
            sessions.splice(i, 1);
        publish();
        return { erased: true };
      },
      get: async (request, context) => {
        if (refreshDelayMs) {
          await new Promise((resolve) => setTimeout(resolve, refreshDelayMs));
          context.signal.throwIfAborted();
        }
        if (failure === "refresh")
          throw new ConnectError(
            "Project refresh is unavailable",
            Code.Unavailable,
          );
        const project = projects.find((p) => matchesProject(p, request.ref));
        if (!project)
          throw new ConnectError("Project not found", Code.NotFound);
        return clone(ProjectSchema, project);
      },
      patch: (request, context) => {
        const index = projects.findIndex(
          (p) =>
            request.ref?.key.case === "id" &&
            p.id.every(
              (b, i) => b === (request.ref!.key.value as Uint8Array)[i],
            ),
        );
        if (index < 0)
          throw new ConnectError("Project not found", Code.NotFound);
        if (unavailable)
          throw new ConnectError("Project is unavailable", Code.Unavailable);
        const project = projects[index]!;
        if (
          request.dateUpdated?.seconds !== project.dateUpdated?.seconds ||
          request.dateUpdated?.nanos !== project.dateUpdated?.nanos
        )
          throw new ConnectError(
            "Project changed. Refresh and try again.",
            Code.FailedPrecondition,
          );
        const updated = clone(ProjectSchema, project);
        for (const field of ["name", "alias", "desc"] as const) {
          if (!isFieldSet(request, ProjectPatchRequestSchema.field[field]))
            continue;
          if (
            field === "alias" &&
            projects.some((p, n) => n !== index && p.alias === request.alias)
          )
            throw new ConnectError(
              "Project alias is already in use",
              Code.AlreadyExists,
            );
          updated[field] = request[field];
        }
        // A map patch replaces what is stored, which is how the icon is both
        // set and cleared: the client sends the labels it wants to be there.
        if (Object.keys(request.labels).length) updated.labels = request.labels;
        updated.dateUpdated = timestampFromDate(new Date());
        projects[index] = updated;
        calls.push({
          method: "project.patch",
          project: projectId(project),
          signal: context.signal,
        });
        publish();
        return clone(ProjectSchema, updated);
      },
      async *download(request, context) {
        const project = projects.find((p) => matchesProject(p, request.ref));
        if (!project)
          throw new ConnectError("Project not found", Code.NotFound);
        calls.push({
          method: "download",
          project: projectId(project),
          signal: context.signal,
        });
        if (unavailable)
          throw new ConnectError("Workspace is unavailable", Code.Unavailable);
        const data = new TextEncoder().encode(
          project === projects[1]
            ? "ref: refs/heads/api-main\n"
            : "ref: refs/heads/ui/dashboard\n",
        );
        yield { data, totalSize: BigInt(data.length) };
      },
    });
    router.service(SessionService, {
      transcript: (request, context) => {
        const id = String(request.ref?.key.value);
        const session = sessions.find((s) => s.runtimeId === id);
        if (!session)
          throw new ConnectError("Session not found", Code.NotFound);
        calls.push({
          method: "transcript",
          session: id,
          signal: context.signal,
        });
        const time = activityTimes.get(id);
        return {
          events: time
            ? [
                {
                  ...event(9, "assistant", "Latest response"),
                  timeMs: BigInt(time),
                },
              ]
            : [],
          snapshotSeq: session.status?.lastSeq,
        };
      },
      conversationStats: (request, context) => {
        const project = projects.find((p) =>
          matchesProject(p, request.project),
        );
        if (!project)
          throw new ConnectError(
            "A project scope is required",
            Code.InvalidArgument,
          );
        calls.push({
          method: "stats",
          project: projectId(project),
          signal: context.signal,
        });
        const toMs = request.toMs || BigInt(now);
        const fromMs = request.fromMs || toMs - 30n * 86400000n;
        const count = sessions.filter(
          (session) =>
            session.project &&
            projectId(session.project) === projectId(project),
        ).length;
        const scale = count * (projects.indexOf(project) + 1);
        const values = () => ({
          finishedTurns: BigInt(scale),
          inputTokens: BigInt(scale * 400),
          outputTokens: BigInt(scale * 100),
          cacheReadTokens: BigInt(scale * 1000),
          cacheWriteTokens: BigInt(scale * 50),
          tokenReportedTurns: BigInt(scale),
          costReportedTurns: BigInt(scale),
          reportedCostUsd: scale * 0.04,
        });
        const days = [0, 1, 7]
          .map((offset) => ({
            date: new Date(now - offset * 86400000).toISOString().slice(0, 10),
            values: values(),
          }))
          .filter(({ date }) => {
            const start = BigInt(Date.parse(date + "T00:00:00Z"));
            return start < toMs && start + 86400000n > fromMs;
          });
        const total = values();
        for (const name of [
          "finishedTurns",
          "inputTokens",
          "outputTokens",
          "cacheReadTokens",
          "cacheWriteTokens",
          "tokenReportedTurns",
          "costReportedTurns",
        ] as const)
          total[name] *= BigInt(days.length);
        total.reportedCostUsd =
          Math.round(total.reportedCostUsd * days.length * 100) / 100;
        return {
          fromMs,
          toMs,
          generatedMs: BigInt(now),
          complete: true,
          total,
          days,
        };
      },

      add: (request, context) => {
        const project = projects.find((p) =>
          matchesProject(p, request.project),
        );
        if (!project)
          throw new ConnectError("Project not found", Code.NotFound);
        if (unavailable)
          throw new ConnectError(
            "Session creation is unavailable",
            Code.Unavailable,
          );
        const prior = sessions.find((s) => s.clientId === request.clientId);
        if (prior) return clone(SessionSchema, prior);
        const number = sessions.length + 1;
        const session = create(SessionSchema, {
          id: Uint8Array.from({ length: 16 }, (_, i) =>
            i === 0 ? project.id[0]! : i === 15 ? number : 0,
          ),
          runtimeId: `${project.alias}-created-${number}`,
          alias: `new-${number}`,
          name: request.name,
          clientId: request.clientId,
          model: request.model,
          project,
          account: { id: new Uint8Array([11]) },
          agent: "codex",
          status: { state: "created" },
        });
        calls.push({
          method: "add",
          session: session.runtimeId,
          project: projectId(project),
          signal: context.signal,
        });
        sessions.push(session);
        publish();
        return clone(SessionSchema, session);
      },
      get: (request, context) => {
        const id = String(request.ref?.key.value);
        calls.push({ method: "get", session: id, signal: context.signal });
        const session = sessions.find((s) => s.runtimeId === id);
        if (!session)
          throw new ConnectError("Session not found", Code.NotFound);
        return clone(SessionSchema, session);
      },
      // Sizes are what the project's session list compares, so they differ per
      // session and one of them is large enough to be worth acting on.
      storage: (request) => {
        const id = String(request.key.value);
        const found = sessions.findIndex((s) => s.runtimeId === id);
        const scale = BigInt(Math.max(0, found) + 1);
        return create(SessionStorageReplySchema, {
          journalBytes: 4_194_304n * scale,
          providerBytes: 268_435_456n * scale,
          profileBytes: 1_048_576n * scale,
          totalBytes: (4_194_304n + 268_435_456n + 1_048_576n) * scale,
        });
      },
      stop: (request, context) => control("stop", request, context.signal),
      start: (request, context) => control("start", request, context.signal),
      resume: (request, context) => control("resume", request, context.signal),
      patch: (request, context) => {
        const id = String(request.ref?.key.value);
        calls.push({ method: "patch", session: id, signal: context.signal });
        const index = sessions.findIndex((s) => s.runtimeId === id);
        if (index < 0)
          throw new ConnectError("Session not found", Code.NotFound);
        if (unavailable)
          throw new ConnectError("Session is unavailable", Code.Unavailable);
        const updated = clone(SessionSchema, sessions[index]!);
        if (isFieldSet(request, SessionPatchRequestSchema.field.alias)) {
          if (
            sessions.some(
              (s) =>
                s.runtimeId !== id &&
                projectId(s.project) === projectId(updated.project) &&
                s.alias === request.alias,
            )
          )
            throw new ConnectError(
              "Session alias is already in use",
              Code.AlreadyExists,
            );
          updated.alias = request.alias;
        }
        if (isFieldSet(request, SessionPatchRequestSchema.field.name))
          updated.name = request.name;
        sessions[index] = updated;
        publish();
        return updated;
      },
      erase: (request, context) => {
        const index = sessions.findIndex((s) =>
          request.key.case === "id"
            ? key(s.id) === key(request.key.value)
            : s.runtimeId === request.key.value ||
              s.alias === request.key.value,
        );
        const id = sessions[index]?.runtimeId || "";
        calls.push({ method: "erase", session: id, signal: context.signal });
        if (index < 0) return { erased: false };
        if (
          unavailable ||
          (["erase", "control"].includes(failure) &&
            sessions[index]!.alias === "elm")
        )
          throw new ConnectError(
            "Simulated session action failure",
            Code.Unavailable,
          );
        sessions.splice(index, 1);
        publish();
        return { erased: true };
      },
    });
    router.service(AuthBindingService, {
      add: (request, context) => {
        calls.push({
          method: "binding",
          project: String(request.project?.key.value),
          signal: context.signal,
        });
        return { bindingId: "storybook-binding" };
      },
    });
    function control(
      kind: "stop" | "resume" | "start",
      request: { ref?: { key: { value?: unknown } }; runId: string },
      signal: AbortSignal,
    ) {
      const id = String(request.ref?.key.value);
      calls.push({ method: kind, session: id, signal });
      const index = sessions.findIndex((s) => s.runtimeId === id);
      if (index < 0) throw new ConnectError("Session not found", Code.NotFound);
      if (
        unavailable ||
        (failure === "control" && sessions[index]!.alias === "elm")
      )
        throw new ConnectError(
          "Simulated session action failure",
          Code.Unavailable,
        );
      const updated = clone(SessionSchema, sessions[index]!);
      if (updated.status!.runId !== request.runId)
        throw new ConnectError("Session run changed", Code.FailedPrecondition);
      updated.status!.state = kind === "stop" ? "stopped" : "idle";
      if (kind !== "stop") updated.status!.runId = `resumed-${++run}`;
      updated.status!.pending = [];
      sessions[index] = updated;
      publish();
      return updated;
    }
  });
  const c = new Connection(
    `${location.origin}/storybook-projects/${crypto.randomUUID()}`,
    transport,
  );
  return {
    c,
    projects,
    sessions,
    calls,
    activityTimes,
    notifications,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}
