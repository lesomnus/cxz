import { Code, ConnectError } from "@connectrpc/connect";
import { EngineMode, type EngineInfo } from "#gen/cxz/installation_pb";

/**
 * What came of asking an installation about itself. The refusals are answers a
 * page explains rather than failures it reports: a member of a hub may not ask
 * the hub's own installation, an older manager has no such call, and an
 * installation on Kubernetes has no Docker engine.
 */
export type Answer<T> =
  | { kind: "ready"; value: T }
  | { kind: "forbidden" | "unsupported" | "unavailable" };

const refusals = new Map<Code, "forbidden" | "unsupported" | "unavailable">([
  [Code.PermissionDenied, "forbidden"],
  [Code.Unimplemented, "unsupported"],
  [Code.NotFound, "unsupported"],
  [Code.FailedPrecondition, "unavailable"],
]);

export async function ask<T>(request: Promise<T>): Promise<Answer<T>> {
  try {
    return { kind: "ready", value: await request };
  } catch (error) {
    const kind = refusals.get(ConnectError.from(error).code);
    if (!kind) throw error;
    return { kind };
  }
}

/** Which control an engine in this state has a use for. */
export function engineControls(info: EngineInfo) {
  const running = info.state === "running";
  return {
    running,
    // The manager refuses to start an engine whose saved mode is off.
    canStart: !running && info.mode === EngineMode.DIND,
    // Settings saved since it started; the running engine keeps its own image.
    imageDiffers:
      running &&
      !!info.configuredImage &&
      !!info.image &&
      info.configuredImage !== info.image,
  };
}

/** Docker lists every removed record before the line a person wants. */
export const pruneSummary = (output: string) =>
  output.trim().split("\n").at(-1)!.trim();
