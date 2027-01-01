import { create } from "@bufbuild/protobuf";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectDownloadReplySchema } from "#gen/cxz/project_svc_pb";
import { STREAM_STALL_MS } from "#src/shared/api/stream-deadline.ts";
import { containerDownload } from "./composer-download";

afterEach(() => vi.useRealTimers());

const clientFor = (size: bigint, chunks: Uint8Array[]) => ({
  download: vi.fn(async function* () {
    yield create(ProjectDownloadReplySchema, { totalSize: size });
    for (const data of chunks)
      yield create(ProjectDownloadReplySchema, { data });
  }),
});

it("downloads chunked binary bytes through the project-scoped API, including empty files", async () => {
  const signal = new AbortController().signal;
  const client = clientFor(4n, [
    new Uint8Array([0, 255]),
    new Uint8Array([13, 10]),
  ]);
  const blob = await containerDownload(
    client,
    "project-2",
    "~/file.bin",
    signal,
  );
  expect([...new Uint8Array(await blob.arrayBuffer())]).toEqual([
    0, 255, 13, 10,
  ]);
  expect(client.download).toHaveBeenCalledWith(
    {
      ref: { key: { case: "alias", value: "project-2" } },
      path: "~/file.bin",
    },
    { signal: expect.any(AbortSignal) },
  );
  expect(
    (await containerDownload(clientFor(0n, []), "p", "/empty", signal)).size,
  ).toBe(0);
});

it("does not produce a saved file after truncated, oversized or canceled transfers", async () => {
  const signal = new AbortController().signal;
  for (const size of [1n, 3n])
    await expect(
      containerDownload(
        clientFor(size, [new Uint8Array([1, 2])]),
        "p",
        "/file",
        signal,
      ),
    ).rejects.toThrow("incomplete");
  const controller = new AbortController();
  controller.abort();
  await expect(
    containerDownload(clientFor(0n, []), "p", "/file", controller.signal),
  ).rejects.toThrow();
});

// A transfer that answers when told to, and ends with the request's signal as
// a real one does.
function slowClient() {
  const waiting: ((reply?: {
    totalSize?: bigint;
    data?: Uint8Array;
  }) => void)[] = [];
  let signal!: AbortSignal;
  const client = {
    download: vi.fn(async function* (
      _: unknown,
      options?: { signal?: AbortSignal },
    ) {
      signal = options!.signal!;
      for (;;) {
        const reply = await new Promise<
          { totalSize?: bigint; data?: Uint8Array } | undefined
        >((resolve, reject) => {
          waiting.push(resolve);
          signal.addEventListener("abort", () => reject(signal.reason));
        });
        if (!reply) return;
        yield create(ProjectDownloadReplySchema, reply);
      }
    }),
  };
  return {
    client,
    aborted: () => signal.aborted,
    async reply(
      after: number,
      value?: { totalSize?: bigint; data?: Uint8Array },
    ) {
      await vi.advanceTimersByTimeAsync(after);
      waiting.shift()!(value);
      await vi.advanceTimersByTimeAsync(0);
    },
  };
}

it("reports the latest received and total bytes every 200ms, including before a pause", async () => {
  vi.useFakeTimers();
  const { client, reply } = slowClient();
  const progress = vi.fn();
  const blob = containerDownload(
    client,
    "p",
    "/file",
    new AbortController().signal,
    progress,
  );
  await reply(0, { totalSize: 6n });
  await reply(50, { data: new Uint8Array(2) });
  expect(progress).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(150);
  await reply(0, { data: new Uint8Array(1) });
  await vi.advanceTimersByTimeAsync(5000);
  expect(progress.mock.calls).toEqual([
    [2, 6],
    [3, 6],
  ]);
  await reply(0, { data: new Uint8Array(3) });
  await reply(0);
  expect((await blob).size).toBe(6);
  await vi.advanceTimersByTimeAsync(1000);
  expect(progress).toHaveBeenCalledTimes(2);
});

it("reports received bytes alone when the total is unknown", async () => {
  vi.useFakeTimers();
  const { client, reply } = slowClient();
  const progress = vi.fn();
  const blob = containerDownload(
    client,
    "p",
    "/file",
    new AbortController().signal,
    progress,
  );
  await reply(0, { data: new Uint8Array(3) });
  await reply(200);
  expect((await blob).size).toBe(3);
  expect(progress.mock.calls).toEqual([[3, undefined]]);
});

it("lets a transfer run past two minutes while bytes keep coming", async () => {
  vi.useFakeTimers();
  const { client, reply } = slowClient();
  const blob = containerDownload(
    client,
    "p",
    "/file",
    new AbortController().signal,
  );
  await reply(0, { totalSize: 10n });
  for (let n = 0; n < 10; n++)
    await reply(STREAM_STALL_MS - 1, { data: new Uint8Array(1) });
  await reply(0);
  expect((await blob).size).toBe(10);
  expect(client.download.mock.calls[0][1]).not.toHaveProperty("timeoutMs");
});

it("ends a transfer that stops sending, and its request with it", async () => {
  vi.useFakeTimers();
  const { client, reply, aborted } = slowClient();
  const failed = vi.fn();
  const done = containerDownload(
    client,
    "p",
    "/file",
    new AbortController().signal,
  ).catch(failed);
  await reply(0, { totalSize: 2n });
  await reply(1000, { data: new Uint8Array(1) });
  await vi.advanceTimersByTimeAsync(STREAM_STALL_MS - 1);
  expect(failed).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(1);
  await done;
  expect(String(failed.mock.calls[0][0])).toContain("File download stalled");
  expect(aborted()).toBe(true);
});

it("cancels a running transfer without producing a file", async () => {
  vi.useFakeTimers();
  const { client, reply, aborted } = slowClient();
  const controller = new AbortController();
  const progress = vi.fn();
  const blob = containerDownload(
    client,
    "p",
    "/file",
    controller.signal,
    progress,
  );
  const refused = expect(blob).rejects.toThrow("Aborted by the user");
  await reply(0, { totalSize: 2n });
  await reply(0, { data: new Uint8Array(1) });
  controller.abort(new Error("Aborted by the user"));
  await refused;
  expect(aborted()).toBe(true);
  await vi.advanceTimersByTimeAsync(1000);
  expect(progress).not.toHaveBeenCalled();
});
