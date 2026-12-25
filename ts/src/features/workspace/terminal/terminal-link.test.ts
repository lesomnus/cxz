import { afterEach, expect, it, vi } from "vitest";
import type { Connection } from "#src/shared/api/connection.ts";
import { ClientErrors } from "#src/shared/errors/client-errors.ts";
import { openTerminal, TERMINAL_INPUT_LIMIT } from "./terminal-link";

class Socket {
  static OPEN = 1;
  static last: Socket;
  readyState = 1;
  bufferedAmount = 0;
  sent: Uint8Array[] = [];
  onmessage?: (event: { data: unknown }) => void;
  onclose?: (event: { code: number }) => void;
  constructor() {
    Socket.last = this;
  }
  send(data: Uint8Array) {
    this.sent.push(data);
  }
  close() {}
}
afterEach(() => vi.unstubAllGlobals());

function open() {
  vi.stubGlobal("WebSocket", Socket);
  const status = vi.fn();
  const c = {
    baseUrl: "https://cxz.test",
    errors: new ClientErrors(),
  } as unknown as Connection;
  const link = openTerminal(c, "web", 80, 24, () => {}, status);
  return { link, status, socket: Socket.last };
}

it("sends as much as the gateway takes, and nothing of what is more", () => {
  const { link, status, socket } = open();
  expect(link.input("x".repeat(TERMINAL_INPUT_LIMIT))).toBe(true);
  const bytes = () => socket.sent.reduce((n, data) => n + data.length, 0);
  expect(bytes()).toBe(TERMINAL_INPUT_LIMIT);
  // Bytes are what counts, and these characters have three each.
  expect(link.input("가".repeat(TERMINAL_INPUT_LIMIT / 2))).toBe(false);
  expect(bytes()).toBe(TERMINAL_INPUT_LIMIT);
  expect(status).not.toHaveBeenCalled();
  expect(link.input("still here")).toBe(true);
});

it("keeps the reason a gateway gives over the socket closing after it", () => {
  const { status, socket } = open();
  socket.onmessage?.({ data: JSON.stringify({ error: "too much input" }) });
  socket.onclose?.({ code: 1008 });
  expect(status).toHaveBeenCalledExactlyOnceWith({ error: "too much input" });
});
