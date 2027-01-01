import { projectRef } from "#src/shared/api/project-id.ts";
import type { Connection } from "#src/shared/api/connection.ts";
import {
  readBy,
  release,
  STREAM_STALL_MS,
} from "#src/shared/api/stream-deadline.ts";
import { t } from "#src/shared/i18n/i18n.ts";

export type DownloadAttachment = (
  path: string,
  signal: AbortSignal,
) => Promise<Blob>;
/** `total` is undefined until the server reports the file's size. */
export type DownloadProgress = (received: number, total?: number) => void;

// How often the TUI redraws its own download.
const PROGRESS_MS = 200;

/**
 * The limit is on silence, not on the transfer: how long a file takes depends
 * on its size and the link, but one that sends nothing has stalled.
 */
export async function containerDownload(
  client: Pick<Connection["projects"], "download">,
  project: string,
  path: string,
  signal: AbortSignal,
  onProgress?: DownloadProgress,
) {
  signal.throwIfAborted();
  const parts: ArrayBuffer[] = [];
  let received = 0n,
    expected: bigint | undefined,
    timer: ReturnType<typeof setTimeout> | undefined;
  // Later bytes join a report that is already due, so the last one before a
  // pause is never left out.
  const changed = () => {
    timer ??= setTimeout(() => {
      timer = undefined;
      onProgress?.(
        Number(received),
        expected === undefined ? undefined : Number(expected),
      );
    }, PROGRESS_MS);
  };
  const controller = new AbortController();
  const abort = () => controller.abort(signal.reason);
  signal.addEventListener("abort", abort, { once: true });
  const stream = client
    .download({ ref: projectRef(project), path }, { signal: controller.signal })
    [Symbol.asyncIterator]();
  try {
    for (;;) {
      const next = await readBy(
        stream.next(),
        STREAM_STALL_MS,
        t("File download stalled"),
      );
      signal.throwIfAborted();
      if (next.done) break;
      const reply = next.value;
      if (
        reply.totalSize > 0n ||
        (expected === undefined && !reply.data.length)
      )
        expected = reply.totalSize;
      received += BigInt(reply.data.length);
      if (
        reply.totalSize < 0n ||
        (expected !== undefined && received > expected)
      )
        throw new Error(t("File download was incomplete"));
      if (reply.data.length) parts.push(new Uint8Array(reply.data).buffer);
      changed();
    }
    if (expected !== undefined && received !== expected)
      throw new Error(t("File download was incomplete"));
    return new Blob(parts, { type: "application/octet-stream" });
  } finally {
    // A stalled or refused transfer is still open on the server.
    clearTimeout(timer);
    controller.abort();
    release(stream);
    signal.removeEventListener("abort", abort);
  }
}

export function saveContainerDownload(blob: Blob, path: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = path.split("/").at(-1) || "download";
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
