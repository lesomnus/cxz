import { ContainerState } from "#gen/cxz/project_pb";
import { BinaryWriter, WireType } from "@bufbuild/protobuf/wire";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ProjectSchema, ProjectStatusSchema } from "#gen/cxz/project_pb";
import {
  checkContainer,
  removeContainer,
  startContainer,
  stopContainer,
} from "./project-container";

function fixture() {
  const project = create(ProjectSchema, {
    id: new Uint8Array(16).fill(1),
    alias: "web",
    status: { containerState: ContainerState.RUNNING },
  });
  const answered = create(ProjectSchema, {
    ...project,
    status: {
      ...project.status!,
      containerState: ContainerState.STOPPED,
    },
  });
  const c = {
    projects: {
      stop: vi.fn().mockResolvedValue(answered),
      start: vi.fn().mockResolvedValue(answered),
      remove: vi.fn().mockResolvedValue(answered),
      check: vi.fn().mockResolvedValue({}),
      erase: vi.fn(),
      get: vi.fn(),
    },
    store: { apply: vi.fn() },
    inventory: { refresh: vi.fn() },
  };
  return {
    project,
    answered,
    c,
    connection: c as unknown as Parameters<typeof stopContainer>[0],
  };
}

describe("project container controls", () => {
  // One function per RPC: a button that says Stop calls StopContainer, and
  // nothing in here archives or deletes anything.
  const controls = [
    { name: "stop", run: stopContainer, rpc: "stop" },
    { name: "start", run: startContainer, rpc: "start" },
    { name: "remove", run: removeContainer, rpc: "remove" },
  ] as const;
  for (const control of controls) {
    it(`${control.name} calls ${control.rpc} by UUID and keeps the project`, async () => {
      const f = fixture();
      const result = await control.run(f.connection, f.project);
      expect(f.c.projects[control.rpc]).toHaveBeenCalledExactlyOnceWith(
        {
          ref: { key: { case: "id", value: f.project.id } },
          clientId: expect.any(String),
        },
        { timeoutMs: 120_000 },
      );
      for (const other of controls) {
        if (other.rpc !== control.rpc)
          expect(f.c.projects[other.rpc]).not.toHaveBeenCalled();
      }
      expect(f.c.projects.erase).not.toHaveBeenCalled();
      expect(result.alias).toBe("web");
      expect(f.c.store.apply).toHaveBeenCalledWith("cxz.Project", [
        { key: f.answered.id, value: f.answered },
      ]);
      expect(f.c.inventory.refresh).toHaveBeenCalledOnce();
    });
  }
  // Consent is sent only with the answer to the question; a plain start never
  // trusts on anyone's behalf.
  it("start sends trust only when it was given", async () => {
    const f = fixture();
    await startContainer(f.connection, f.project, true);
    expect(f.c.projects.start).toHaveBeenCalledExactlyOnceWith(
      {
        ref: { key: { case: "id", value: f.project.id } },
        clientId: expect.any(String),
        trustConfig: true,
      },
      { timeoutMs: 120_000 },
    );
  });
  it("start names a configuration only when one was chosen", async () => {
    const f = fixture();
    await startContainer(
      f.connection,
      f.project,
      false,
      ".devcontainer/api/devcontainer.json",
    );
    expect(f.c.projects.start).toHaveBeenCalledExactlyOnceWith(
      {
        ref: { key: { case: "id", value: f.project.id } },
        clientId: expect.any(String),
        config: ".devcontainer/api/devcontainer.json",
      },
      { timeoutMs: 30 * 60_000 },
    );
  });
  it("preserves local state on failure and does not retry", async () => {
    const f = fixture();
    f.c.projects.stop.mockRejectedValue(new Error("Stop failed"));
    await expect(stopContainer(f.connection, f.project)).rejects.toThrow(
      "Stop failed",
    );
    expect(f.c.projects.stop).toHaveBeenCalledOnce();
    expect(f.c.store.apply).not.toHaveBeenCalled();
    expect(f.c.inventory.refresh).not.toHaveBeenCalled();
  });
});

describe("a start that its caller did not see the end of", () => {
  afterEach(() => void vi.useRealTimers());
  const timedOut = new ConnectError("timed out", Code.DeadlineExceeded);
  const offline = ConnectError.from(new TypeError("Failed to fetch"));
  function became(
    status: MessageInitShape<typeof ProjectStatusSchema>,
    error: unknown = timedOut,
  ) {
    const f = fixture();
    f.project.status = undefined;
    f.c.projects.start.mockRejectedValue(error);
    const now = create(ProjectSchema, {
      ...f.project,
      status: create(ProjectStatusSchema, status),
    });
    f.c.projects.get.mockResolvedValue(now);
    return { ...f, now };
  }
  it.each([timedOut, offline])(
    "is going on while the project says so: %s",
    async (error) => {
      const f = became({ provisionState: "running" }, error);
      await expect(startContainer(f.connection, f.project)).resolves.toBe(
        f.now,
      );
      expect(f.c.projects.start).toHaveBeenCalledOnce();
      expect(f.c.store.apply).toHaveBeenCalledWith("cxz.Project", [
        { key: f.now.id, value: f.now },
      ]);
    },
  );
  it("succeeded when the project runs", async () => {
    const f = became({
      provisionState: "complete",
      containerState: ContainerState.RUNNING,
    });
    await expect(startContainer(f.connection, f.project)).resolves.toBe(f.now);
  });
  it("failed for the reason that was recorded, not for the deadline", async () => {
    const f = became({
      provisionState: "failed",
      provisionAttempt: 1n,
      error: "docker compose: no such image",
    });
    await expect(startContainer(f.connection, f.project)).rejects.toThrow(
      "docker compose: no such image",
    );
  });
  it("did not happen when nothing changed since before it", async () => {
    const f = became({
      provisionState: "failed",
      provisionAttempt: 1n,
      error: "an older failure",
    });
    f.project.status = f.now.status;
    await expect(startContainer(f.connection, f.project)).rejects.toBe(
      timedOut,
    );
  });
  it("is asked about until the connection is back, and not for ever", async () => {
    vi.useFakeTimers();
    const f = became({ provisionState: "running" }, offline);
    f.c.projects.get
      .mockRejectedValueOnce(offline)
      .mockRejectedValueOnce(offline);
    const back = startContainer(f.connection, f.project);
    await vi.runAllTimersAsync();
    await expect(back).resolves.toBe(f.now);
    expect(f.c.projects.get).toHaveBeenCalledTimes(3);

    f.c.projects.get.mockRejectedValue(offline);
    const never = expect(
      startContainer(f.connection, f.project),
    ).rejects.toThrow("It may still be");
    await vi.runAllTimersAsync();
    await never;
  });
  it("leaves what the server answered alone", async () => {
    const refused = new ConnectError("needs trust", Code.FailedPrecondition);
    const f = became({ provisionState: "running" }, refused);
    await expect(startContainer(f.connection, f.project)).rejects.toBe(refused);
    expect(f.c.projects.get).not.toHaveBeenCalled();
  });
});

describe("checking a configuration before the container goes", () => {
  const asks = (...findings: string[]) => {
    const error = new ConnectError(
      [
        "devcontainer configuration requires explicit trust:",
        ...findings,
        "inspect these settings and explicitly pass --trust-config if trusted",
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
          .finish(),
      },
    ];
    return error;
  };
  // What the manager answers without a yes and with one, in turn.
  async function check(
    answers: { no?: unknown[]; yes?: unknown[] },
    agreed?: string[],
  ) {
    const f = fixture();
    const { no = [], yes = [] } = answers;
    f.c.projects.check.mockImplementation(async ({ trustConfig }) => {
      const error = (trustConfig ? yes : no).shift();
      if (error) throw error;
      return {};
    });
    const asked = await checkContainer(
      f.connection,
      f.project,
      "next.json",
      agreed?.map((text) => ({ text, kind: "unknown" })),
    ).finally(() => {
      expect(f.c.projects.remove).not.toHaveBeenCalled();
      expect(f.c.projects.start).not.toHaveBeenCalled();
    });
    return {
      asked: asked?.map(({ text }) => text),
      trusted: f.c.projects.check.mock.calls.filter(
        ([request]) => request.trustConfig,
      ).length,
    };
  }
  it("has nothing to ask about an ordinary one", async () => {
    expect(await check({})).toEqual({ asked: undefined, trusted: 0 });
  });
  it("asks before anyone said yes", async () => {
    expect(await check({ no: [asks("a")] })).toEqual({
      asked: ["a"],
      trusted: 0,
    });
  });
  it("takes a yes to what was shown", async () => {
    expect(await check({ no: [asks("a")] }, ["a"])).toEqual({
      asked: undefined,
      trusted: 1,
    });
  });
  it("asks again when it is not what was shown", async () => {
    expect(await check({ no: [asks("a", "b")] }, ["a"])).toEqual({
      asked: ["a", "b"],
      trusted: 0,
    });
  });
  it("asks about all of it when the image brings up more", async () => {
    expect(
      await check(
        { no: [asks("a"), asks("a", "image")], yes: [asks("image")] },
        ["a"],
      ),
    ).toEqual({ asked: ["a", "image"], trusted: 1 });
  });
  it("passes on a refusal", async () => {
    const refusal = new ConnectError("outside", Code.InvalidArgument);
    await expect(check({ no: [refusal] })).rejects.toBe(refusal);
  });
  it("stops before replacing a container when the check is unavailable", async () => {
    const missing = new ConnectError("unknown method", Code.Unimplemented);
    await expect(check({ no: [missing] })).rejects.toBe(missing);
    await expect(
      check({ no: [asks("a")], yes: [missing] }, ["a"]),
    ).rejects.toBe(missing);
  });
});
