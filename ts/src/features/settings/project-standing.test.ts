import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";
import { RenderDevcontainerReplySchema } from "#gen/cxz/installation_pb";
import { eachOf, standingOf } from "./project-standing";

it("tells no from not known", () => {
  expect(
    standingOf(
      create(RenderDevcontainerReplySchema, {
        defaultTemplate: false,
        outdated: true,
      }),
    ),
  ).toEqual({ defaultTemplate: false, outdated: true });
  expect(standingOf(create(RenderDevcontainerReplySchema))).toEqual({
    defaultTemplate: undefined,
    outdated: undefined,
  });
});

it("runs each once and no more than some at a time", async () => {
  let running = 0;
  let most = 0;
  const seen: number[] = [];
  await eachOf([1, 2, 3, 4, 5], 2, async (item) => {
    most = Math.max(most, ++running);
    await Promise.resolve();
    seen.push(item);
    running--;
  });
  expect(seen.sort()).toEqual([1, 2, 3, 4, 5]);
  expect(most).toBe(2);
});
