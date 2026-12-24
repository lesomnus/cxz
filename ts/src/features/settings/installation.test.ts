import { Code, ConnectError } from "@connectrpc/connect";
import { create } from "@bufbuild/protobuf";
import { expect, test } from "vitest";
import { EngineInfoSchema, EngineMode } from "#gen/cxz/installation_pb";
import { ask, engineControls, pruneSummary } from "./installation";

test.each([
  [Code.PermissionDenied, "forbidden"],
  [Code.Unimplemented, "unsupported"],
  [Code.NotFound, "unsupported"],
  [Code.FailedPrecondition, "unavailable"],
])("a refusal with code %s is an answer", async (code, kind) => {
  await expect(
    ask(Promise.reject(new ConnectError("refused", code))),
  ).resolves.toEqual({ kind });
});

test("other failures stay failures", async () => {
  const error = new ConnectError("gone", Code.Unavailable);
  await expect(ask(Promise.reject(error))).rejects.toBe(error);
  await expect(ask(Promise.resolve(1))).resolves.toEqual({
    kind: "ready",
    value: 1,
  });
});

const engine = (init: object) =>
  engineControls(create(EngineInfoSchema, { mode: EngineMode.DIND, ...init }));

test("an engine starts only when it is not running and its mode allows it", () => {
  expect(engine({ state: "running" })).toMatchObject({
    running: true,
    canStart: false,
  });
  expect(engine({ state: "stopped" }).canStart).toBe(true);
  expect(engine({ state: "not running" }).canStart).toBe(true);
  expect(engine({ state: "not running", mode: EngineMode.OFF }).canStart).toBe(
    false,
  );
});

test("a newer saved image is reported only for a running engine", () => {
  const images = { image: "docker:28", configuredImage: "docker:29" };
  expect(engine({ state: "running", ...images }).imageDiffers).toBe(true);
  expect(engine({ state: "stopped", ...images }).imageDiffers).toBe(false);
  expect(
    engine({ state: "running", image: "docker:29", configuredImage: "" })
      .imageDiffers,
  ).toBe(false);
});

test("a prune is summarized by its last line", () => {
  expect(pruneSummary("ID\tSIZE\nabc\t1MB\n\nTotal:\t1MB\n")).toBe(
    "Total:\t1MB",
  );
  expect(pruneSummary("")).toBe("");
});
