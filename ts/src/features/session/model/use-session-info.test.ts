import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { watchReset } from "./use-session-info";

beforeEach(() => {
  vi.useFakeTimers({ now: 0 });
  vi.stubGlobal("window", new EventTarget());
  vi.stubGlobal("document", new EventTarget());
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("calls back once at the reset, with one timer until then", () => {
  const reached = vi.fn();
  watchReset(10000, reached);
  vi.advanceTimersByTime(9999);
  expect(reached).not.toHaveBeenCalled();
  expect(vi.getTimerCount()).toBe(1);
  vi.advanceTimersByTime(1);
  expect(reached).toHaveBeenCalledTimes(1);
  expect(vi.getTimerCount()).toBe(0);
  window.dispatchEvent(new Event("focus"));
  expect(reached).toHaveBeenCalledTimes(1);
});

it.each([
  ["focus", () => window],
  ["visibilitychange", () => document],
])("notices on %s a reset that passed while asleep", (type, target) => {
  const reached = vi.fn();
  watchReset(10000, reached);
  target().dispatchEvent(new Event(type));
  expect(reached).not.toHaveBeenCalled();
  expect(vi.getTimerCount()).toBe(1);
  // The clock moves on without the timers, as in a suspended machine.
  vi.setSystemTime(10000);
  target().dispatchEvent(new Event(type));
  expect(reached).toHaveBeenCalledTimes(1);
  expect(vi.getTimerCount()).toBe(0);
});

it("waits for a reset further away than one timer can", () => {
  const reached = vi.fn();
  const month = 30 * 24 * 3600_000;
  watchReset(month, reached);
  vi.advanceTimersByTime(month - 1);
  expect(reached).not.toHaveBeenCalled();
  vi.advanceTimersByTime(1);
  expect(reached).toHaveBeenCalledTimes(1);
});

it("leaves nothing behind when stopped", () => {
  const reached = vi.fn();
  const stop = watchReset(10000, reached);
  stop();
  expect(vi.getTimerCount()).toBe(0);
  vi.setSystemTime(10000);
  window.dispatchEvent(new Event("focus"));
  document.dispatchEvent(new Event("visibilitychange"));
  expect(reached).not.toHaveBeenCalled();
});
