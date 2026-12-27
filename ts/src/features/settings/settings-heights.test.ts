import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { heightOf, keepHeight, SETTINGS_HEIGHTS_KEY } from "./settings-heights";

const kept = new Map<string, string>();
beforeEach(() => {
  kept.clear();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => kept.get(key) ?? null,
    setItem: (key: string, value: string) => void kept.set(key, value),
  });
});
afterEach(() => vi.unstubAllGlobals());

test("a height is kept for a part and about the same width", () => {
  keepHeight("engine", 844, 229);
  expect(heightOf("engine", 846)).toBe(229);
  expect(heightOf("engine", 278)).toBeUndefined();
  expect(heightOf("version", 844)).toBeUndefined();
  keepHeight("engine", 844, 255);
  expect(heightOf("engine", 844)).toBe(255);
});

test("what is kept is bounded, and something else there is ignored", () => {
  for (let i = 0; i < 250; i++) keepHeight(`part-${i}`, 800, 10);
  expect(heightOf("part-0", 800)).toBeUndefined();
  expect(heightOf("part-249", 800)).toBe(10);
  for (const value of ["", "[1]", "null", '{"engine 850":"tall"}']) {
    kept.set(SETTINGS_HEIGHTS_KEY, value);
    expect(heightOf("engine", 844)).toBeUndefined();
  }
});

test("without storage there is no height and no error", () => {
  vi.stubGlobal("localStorage", undefined);
  keepHeight("engine", 844, 229);
  expect(heightOf("engine", 844)).toBeUndefined();
});
