import { create } from "@bufbuild/protobuf";
import { expect, it, vi } from "vitest";
import { SessionRefSchema } from "#gen/cxz/session_svc_pb";
import {
  canChangePermission,
  changePermission,
  isPermissionMode,
  permissionModeLabel,
} from "./session-permission";

const ref = create(SessionRefSchema, {
  key: { case: "runtimeId", value: "session" },
});
const client = (status: string) => ({
  permission: vi.fn().mockResolvedValue({ clientId: "", status }),
});

it("asks the supervisor to save the mode for this run", async () => {
  const api = client("accepted");
  await changePermission(api, ref, "run", "full");
  await changePermission(api, ref, "run", "ask");
  const [first, second] = api.permission.mock.calls.map(([request]) => request);
  expect(first).toMatchObject({ ref, runId: "run", mode: "full" });
  expect(second).toMatchObject({ ref, runId: "run", mode: "ask" });
  expect(first.clientId).not.toBe(second.clientId);
});

it("reports a change that was not accepted", async () => {
  await expect(
    changePermission(client("delivery_unknown"), ref, "run", "full"),
  ).rejects.toThrow("not confirmed");
});

it("allows a change only in the states the supervisor accepts", () => {
  for (const state of ["idle", "working", "waiting_input"])
    expect(canChangePermission("run", state)).toBe(true);
  for (const state of ["", "created", "starting", "stopped", "failed"])
    expect(canChangePermission("run", state)).toBe(false);
  expect(canChangePermission("", "idle")).toBe(false);
});

it("recognizes only the two saved modes", () => {
  expect(isPermissionMode({ kind: "permission", text: "ask" })).toBe(true);
  expect(isPermissionMode({ kind: "permission", text: "full" })).toBe(true);
  expect(isPermissionMode({ kind: "permission", text: "other" })).toBe(false);
  expect(isPermissionMode({ kind: "assistant", text: "full" })).toBe(false);
  expect(permissionModeLabel("default")).toBeUndefined();
});
