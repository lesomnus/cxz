import { create, toBinary, fromBinary } from "@bufbuild/protobuf";
import { expect, it } from "vitest";
import {
  McpConnectionSchema,
  McpEntrySchema,
  McpKind,
  McpServerPutRequestSchema,
} from "#gen/cxz/mcp_pb";
import {
  draftOf,
  problemOf,
  projectServers,
  putRequest,
  secretRow,
  waitingFor,
} from "./mcp-data";

const local = create(McpEntrySchema, {
  id: "tools",
  server: {
    name: "Tools",
    kind: McpKind.STDIO,
    enabled: true,
    command: "npx",
    args: ["-y", "a b", "two\nlines"],
  },
  effective: true,
  envKeys: ["MODE", "TOKEN"],
});
const none = () => false;

it("keeps by name what was not entered again, and drops what was removed", () => {
  const draft = draftOf(local);
  expect(putRequest(draft, local)).toEqual({
    id: "tools",
    server: {
      name: "Tools",
      kind: McpKind.STDIO,
      enabled: true,
      command: "npx",
      args: ["-y", "a b", "two\nlines"],
      env: {},
    },
    keepEnv: ["MODE", "TOKEN"],
  });
  const [mode, token] = draft.env;
  const added = { ...secretRow("EMPTY"), value: "" };
  expect(
    putRequest({ ...draft, env: [{ ...mode, value: "fast" }, added] }, local),
  ).toMatchObject({
    server: { env: { MODE: "fast", EMPTY: "" } },
    keepEnv: [],
  });
  // A value entered anew for a name that is stored replaces it.
  expect(
    putRequest(
      { ...draft, env: [mode, { ...secretRow(token.name), value: "" }] },
      local,
    ),
  ).toMatchObject({ server: { env: { TOKEN: "" } }, keepEnv: ["MODE"] });
});

it("sends nothing of the other kind when a server becomes one", () => {
  const draft = {
    ...draftOf(local),
    kind: McpKind.HTTP as const,
    url: " https://example.test/mcp ",
    headers: [{ ...secretRow("Authorization"), value: "Bearer x" }],
  };
  expect(putRequest(draft, local)).toEqual({
    id: "tools",
    server: {
      name: "Tools",
      kind: McpKind.HTTP,
      enabled: true,
      url: "https://example.test/mcp",
      headers: { Authorization: "Bearer x" },
    },
    keepHeaders: [],
  });
});

it("takes an argument from each line and the ID for a missing name", () => {
  const request = putRequest({
    ...draftOf(),
    id: "tools",
    command: "npx",
    args: "-y\r\n\n  a b\n",
  });
  expect(request.server).toMatchObject({
    name: "tools",
    args: ["-y", "  a b"],
    enabled: false,
  });
});

it("says what is wrong before asking", () => {
  const draft = { ...draftOf(), id: "tools" };
  expect(problemOf(draft, none)).toBeUndefined();
  expect(problemOf({ ...draft, id: "-x" }, none)).toContain("ID");
  expect(problemOf(draft, () => true)).toContain("registered already");
  expect(problemOf({ ...draft, env: [secretRow()] }, none)).toContain(
    "no name",
  );
  const twice = [secretRow("A", true), secretRow("A")];
  expect(problemOf({ ...draft, env: twice }, none)).toContain("twice");
  // What is not sent is not looked at.
  expect(problemOf({ ...draft, headers: twice }, none)).toBeUndefined();
});

it("tells a project's own off from what it inherits, over the wire too", () => {
  const off = create(McpEntrySchema, { ...local, override: false });
  const read = fromBinary(McpEntrySchema, toBinary(McpEntrySchema, off));
  expect(projectServers([local, read]).map((item) => item.decision)).toEqual([
    undefined,
    false,
  ]);
});

it("says what a session's next start adds and drops", () => {
  const connection = create(McpConnectionSchema, {
    servers: { gone: "connected", cxz_tasks: "not connected" },
  });
  const entries = [
    local,
    create(McpEntrySchema, { id: "cxz_tasks", effective: true }),
    create(McpEntrySchema, { id: "off" }),
  ];
  expect(waitingFor(connection, entries)).toEqual({
    adds: ["tools"],
    drops: ["gone"],
  });
});

it("fits the request the Manager takes", () => {
  const request = create(
    McpServerPutRequestSchema,
    putRequest(draftOf(local), local),
  );
  expect(request.keepEnv).toEqual(["MODE", "TOKEN"]);
});
