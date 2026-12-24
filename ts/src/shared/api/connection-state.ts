import { ConnectError } from "@connectrpc/connect";
import { t } from "#src/shared/i18n/i18n.ts";

// The hub's own word on a connection it could not reach (connectionStateHeader
// in internal/webui). A status cannot say it: a 502 or 503 may equally be the
// answer of the gateway behind the hub.
export const connectionStateHeader = "cxz-connection-state";

/**
 * Why a connection is not usable. `detached` ends by itself when its gateway
 * dials the hub again; `unreachable` is a gateway the hub asked in vain;
 * `failed` is everything else, including a hub that did not answer.
 */
export type ConnectionProblem = "detached" | "unreachable" | "failed";

export function connectionState(
  headers: Headers,
): Exclude<ConnectionProblem, "failed"> | undefined {
  const value = headers.get(connectionStateHeader);
  return value === "detached" || value === "unreachable" ? value : undefined;
}

/**
 * What an answer to a connection's /auth/status means. 401 is always about the
 * browser's session with the hub, whichever connection was asked about: the
 * hub signs in to the others itself and does not pass on a refusal of its own.
 */
export function probeOutcome(
  response: Response,
): "ready" | "signed-out" | ConnectionProblem {
  if (response.status === 401) return "signed-out";
  if (response.ok) return "ready";
  return connectionState(response.headers) ?? "failed";
}

export function connectionProblemMessage(problem: ConnectionProblem) {
  switch (problem) {
    case "detached":
      return t(
        "This connection's gateway is not attached to the hub right now.",
      );
    case "unreachable":
      return t("The hub could not reach this connection's gateway.");
    case "failed":
      return t("Cannot reach cxz");
  }
}

/**
 * A call refused because its connection was not reached otherwise reads
 * "HTTP 503". Any other error is returned as it is.
 */
export function explainConnectionError(error: unknown): unknown {
  if (!(error instanceof ConnectError)) return error;
  const problem = connectionState(error.metadata);
  return problem
    ? new ConnectError(
        connectionProblemMessage(problem),
        error.code,
        error.metadata,
        undefined,
        error,
      )
    : error;
}
