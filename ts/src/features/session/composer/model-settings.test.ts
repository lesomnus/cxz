import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";
import { SessionEventSchema, SessionSchema } from "#gen/cxz/session_pb";
import { catalogTime, modelCatalog } from "./model-settings";

it("keeps when the latest catalog of this run was recorded", () => {
  const event = (seq: bigint, runId: string, timeMs: bigint) =>
    create(SessionEventSchema, {
      seq,
      runId,
      timeMs,
      kind: "models",
      payload: new TextEncoder().encode(
        JSON.stringify({
          models: [{ id: "opus" }],
          source: "initialize",
          applied_reported: false,
        }),
      ),
    });
  const session = create(SessionSchema, { status: { runId: "run" } });
  expect(
    modelCatalog(session, [
      event(1n, "run", 1_000n),
      event(2n, "run", 2_000n),
      event(3n, "other", 3_000n),
    ]),
  ).toMatchObject({
    time: new Date(2_000),
    source: "initialize",
    applied_reported: false,
  });
  expect(modelCatalog(session, [event(1n, "run", 0n)])?.time).toBeUndefined();
});

it("names the day only when the catalog is from another one", () => {
  const time = new Date(2026, 11, 24, 9, 5);
  expect(catalogTime(time, new Date(2026, 11, 24, 23, 0))).toBe("09:05");
  expect(catalogTime(time, new Date(2026, 11, 25, 1, 0))).toMatch(
    /Dec 24.*09:05/,
  );
});
