import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { expect, it, vi } from "vitest";
import { InstallationVersionSchema } from "#gen/cxz/installation_pb";
import { ProjectBackend } from "./project-backend";

it.each([Code.NotFound, Code.Unimplemented, Code.PermissionDenied])(
  "shows the runtime lookup failure (%i) until the user retries",
  async (code) => {
    const version = vi
      .fn()
      .mockRejectedValueOnce(new ConnectError("runtime lookup refused", code))
      .mockResolvedValue(
        create(InstallationVersionSchema, { projectBackend: "docker" }),
      );
    const backend = new ProjectBackend({ version });
    await backend.load();
    expect(backend.snapshot()).toEqual({
      status: "error",
      error: expect.stringContaining("runtime lookup refused"),
    });
    await backend.load();
    expect(version).toHaveBeenCalledTimes(1);
    await backend.load(true);
    expect(backend.snapshot()).toEqual({ status: "ready", kind: "docker" });
  },
);

it("distinguishes a missing runtime from an unfamiliar runtime", async () => {
  const version = vi
    .fn()
    .mockResolvedValueOnce(create(InstallationVersionSchema))
    .mockResolvedValue(
      create(InstallationVersionSchema, { projectBackend: "other" }),
    );
  const backend = new ProjectBackend({ version });
  await backend.load();
  expect(backend.snapshot()).toEqual({
    status: "error",
    error: "The installation did not report a project runtime.",
  });
  await backend.load(true);
  expect(backend.snapshot()).toEqual({ status: "ready", kind: "other" });
});
