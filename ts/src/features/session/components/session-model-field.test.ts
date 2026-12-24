import { expect, it } from "vitest";
import { sessionModelOptions } from "./session-model-field";

const values = (...args: Parameters<typeof sessionModelOptions>) =>
  sessionModelOptions(...args).map(({ value }) => value);

it("offers the provider default once, before the reported models", () => {
  expect(
    values(
      [
        { id: "default", name: "Default" },
        { id: "opus", name: "Opus" },
        { id: "", name: "Broken" },
      ],
      "",
    ),
  ).toEqual(["", "opus"]);
});

it("keeps a saved model that the account does not report", () => {
  expect(values([{ id: "opus", name: "" }], "sonnet")).toEqual([
    "",
    "sonnet",
    "opus",
  ]);
  expect(values([{ id: "opus", name: "" }], "opus")).toEqual(["", "opus"]);
  expect(values([], "sonnet")).toEqual(["", "sonnet"]);
});
