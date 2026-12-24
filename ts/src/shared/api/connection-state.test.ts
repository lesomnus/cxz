import { expect, it } from "vitest";
import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { SessionService } from "#gen/cxz/session_svc_pb";
import { ClientErrors } from "#src/shared/errors/client-errors.ts";
import { diagnosticTransport } from "#src/shared/logs/rpc-diagnostics.ts";
import { connectionState, explainConnectionError } from "./connection-state";

it("reads only the states the hub defines", () => {
  const read = (value?: string) =>
    connectionState(
      new Headers(value ? { "Cxz-Connection-State": value } : {}),
    );
  expect(read("detached")).toBe("detached");
  expect(read("unreachable")).toBe("unreachable");
  expect(read("something-newer")).toBeUndefined();
  expect(read()).toBeUndefined();
});

it("leaves errors that say nothing about the connection alone", () => {
  for (const error of [
    new ConnectError("offline", Code.Unavailable),
    new TypeError("Failed to fetch"),
  ])
    expect(explainConnectionError(error)).toBe(error);
});

// The hub answers in plain text, as http.Error does, so what the header says
// has to survive Connect's reading of a response that is not Connect's.
it.each([
  [
    "detached",
    503,
    "This connection's gateway is not attached to the hub right now.",
  ],
  ["unreachable", 502, "The hub could not reach this connection's gateway."],
])(
  "says why a call over a %s connection failed",
  async (state, status, message) => {
    const errors = new ClientErrors();
    const transport = diagnosticTransport(
      createConnectTransport({
        baseUrl: "https://hub.example/c/@far",
        fetch: async () =>
          new Response(`cxz connection far is ${state}\n`, {
            status,
            headers: {
              "Content-Type": "text/plain; charset=utf-8",
              "Cxz-Connection-State": state,
            },
          }),
      }),
      "https://hub.example/c/@far",
      { errors, write: () => {} },
    );
    const sessions = createClient(SessionService, transport);
    await expect(sessions.list({})).rejects.toMatchObject({
      rawMessage: message,
      code: Code.Unavailable,
    });
    await expect(async () => {
      for await (const _ of sessions.watch({})) {
      }
    }).rejects.toMatchObject({ rawMessage: message });
    expect(errors.snapshot().map((entry) => entry.message)).toEqual([
      message,
      message,
    ]);
  },
);
