import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DetachedProbes, probeDelay } from "./detached-probes";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

it("doubles from the hub's hint and never waits past fifteen seconds", () => {
  expect([0, 1, 2, 3, 50].map((attempt) => probeDelay(attempt, "2"))).toEqual([
    2000, 4000, 8000, 15000, 15000,
  ]);
  expect(probeDelay(0, "3")).toBe(3000);
  expect(probeDelay(0, "600")).toBe(15000);
  // An absent hint, or a form this does not read, is not a reason to spin.
  for (const hint of [
    undefined,
    null,
    "",
    "0",
    "-1",
    "Wed, 21 Oct 2026 07:28:00 GMT",
  ])
    expect(probeDelay(0, hint)).toBe(2000);
});

it("asks later each time until the connection is no longer detached", () => {
  const asked: number[] = [];
  const started = Date.now();
  const probes = new DetachedProbes(
    (handle) => {
      asked.push(Date.now() - started);
      if (asked.length < 5) probes.wait(handle, "2");
      else probes.stop(handle);
    },
    () => true,
  );
  probes.wait("@far", "2");
  vi.advanceTimersByTime(120_000);
  expect(asked).toEqual([2000, 6000, 14000, 29000, 44000]);

  // Detached anew is a new wait, not the tail of the last one.
  probes.wait("@far", "2");
  vi.advanceTimersByTime(2000);
  expect(asked).toHaveLength(6);
});

it("holds a probe that comes due in a hidden tab", () => {
  let visible = false;
  const probe = vi.fn();
  const probes = new DetachedProbes(probe, () => visible);
  probes.wait("@far", "2");
  vi.advanceTimersByTime(60_000);
  expect(probe).not.toHaveBeenCalled();
  visible = true;
  probes.resume();
  probes.resume();
  expect(probe.mock.calls).toEqual([["@far"]]);
});

it("does not ask early when the tab returns, nor after disposal", () => {
  const probe = vi.fn();
  const probes = new DetachedProbes(probe, () => true);
  probes.wait("@far", "2");
  probes.wait("@near", "2");
  probes.resume();
  expect(probe).not.toHaveBeenCalled();
  probes.stop("@near");
  vi.advanceTimersByTime(2000);
  expect(probe.mock.calls).toEqual([["@far"]]);
  probes.wait("@far", "2");
  probes.dispose();
  vi.advanceTimersByTime(60_000);
  probes.resume();
  expect(probe).toHaveBeenCalledTimes(1);
});
