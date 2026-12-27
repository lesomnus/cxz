import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { WatchedRows } from "./watched-rows";

type Row = { id: Uint8Array; name: string };
type Frame = { items: { id: Uint8Array; value?: Row }[] };
const row = (n: number, name: string): Row => ({
  id: new Uint8Array(16).fill(n),
  name,
});
const frame = (...rows: Row[]): Frame => ({
  items: rows.map((value) => ({ id: value.id, value })),
});
const held = (signal: AbortSignal) =>
  new Promise<void>((resolve) =>
    signal.addEventListener("abort", () => resolve(), { once: true }),
  );
const names = (rows: WatchedRows<Row>) =>
  rows.snapshot().rows?.map(({ name }) => name);

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

it("follows changes and removals, and stops with its last listener", async () => {
  let ended = false;
  const rows = new WatchedRows<Row>(async function* (signal) {
    yield frame(row(1, "a"), row(2, "b"));
    yield { items: [{ id: row(1, "").id }, ...frame(row(2, "B")).items] };
    await held(signal);
    ended = true;
  });
  expect(rows.snapshot().rows).toBeUndefined();
  const stop = rows.subscribe(() => {});
  await vi.advanceTimersByTimeAsync(0);
  expect(names(rows)).toEqual(["B"]);
  rows.apply(row(3, "").id, row(3, "c"));
  expect(names(rows)).toEqual(["B", "c"]);
  stop();
  await vi.advanceTimersByTimeAsync(0);
  expect(ended).toBe(true);
});

it("keeps its rows through a lost stream and replaces them with the next", async () => {
  let opened = 0;
  const rows = new WatchedRows<Row>(async function* (signal) {
    if (opened++ === 0) {
      yield frame(row(1, "a"), row(2, "b"));
      throw new ConnectError("lost", Code.Unavailable);
    }
    yield frame(row(2, "b"));
    await held(signal);
  });
  const stop = rows.subscribe(() => {});
  await vi.advanceTimersByTimeAsync(0);
  expect(names(rows)).toEqual(["a", "b"]);
  expect(rows.snapshot().error).toBeDefined();
  await vi.advanceTimersByTimeAsync(500);
  expect(names(rows)).toEqual(["b"]);
  expect(rows.snapshot().error).toBeUndefined();
  stop();
});

it("shows a permanent service error without retrying", async () => {
  const open = vi.fn(async function* (): AsyncGenerator<Frame> {
    throw new ConnectError("unknown", Code.Unimplemented);
  });
  const rows = new WatchedRows<Row>(open);
  const stop = rows.subscribe(() => {});
  await vi.advanceTimersByTimeAsync(120_000);
  expect(rows.snapshot().error).toMatchObject({ code: Code.Unimplemented });
  expect(open).toHaveBeenCalledTimes(1);
  stop();
});
