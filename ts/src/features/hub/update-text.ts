import {
  type LeftOut,
  type NodeUpdate,
  type NodeUpdateRequest,
  type NodeUpdateStatus,
  UpdateRefused,
} from "#src/shared/api/hub-updates.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { errorText } from "./use-hub-list";

/** Who updates a node, or why the hub cannot. */
export function updatedBy(status: NodeUpdateStatus) {
  if (status.refuses === "pinned")
    return t("Kept at {version}", { version: status.pin ?? "" });
  const why = status.refuses && refusalText(status.refuses);
  if (why && status.refuses !== "not_consented") return why;
  switch (status.mode) {
    case "self":
      return t("Updates by itself");
    case "hub":
      return t("From this hub");
    case "manual":
      return t("By hand on its host");
  }
  return why ?? "";
}

/** Why a node did not take an update, "" for a code of another version. */
export function refusalText(code: string) {
  switch (code) {
    case "too_old":
      return t("This node is too old to be updated from the hub");
    case "deployment":
      return t("Managed by its deployment");
    case "not_consented":
      return t("It does not take updates from the hub");
    case "other_hub":
      return t("It takes updates from another hub");
    case "pinned":
      return t("It is kept at one version on its host");
    case "held":
      return t("It was made never to update");
    case "unmanaged":
      return t("It runs a build of its own");
    case "busy":
      return t("An update is under way or waiting already");
    case "up_to_date":
      return t("It is up to date");
    case "not_newer":
      return t("That version is not newer than what it runs");
    case "unknown_version":
      return t("Its release source has no such version");
    case "channel":
      return t("That version is not of the channel it follows");
    case "rate_limited":
      return t("Too many requests; try again later");
    case "suspended":
      return t("This node is suspended");
    case "requester":
      return t("Whoever asked for it may not do so anymore");
    case "other_installation":
      return t("Another installation has joined as this node since");
    case "stopped":
      return t("The sequence was stopped by one that failed");
    case "rolled_back":
      return t("It put the previous version back");
    case "consent_withdrawn":
      return t("It does not take updates from the hub anymore");
    case "superseded":
      return t("It was updated on its host meanwhile");
    case "lost":
      return t("It has not said what became of it");
    case "too_late":
      return t("It had begun already and goes on");
  }
  return "";
}

/** What became of an update, or is becoming of it. */
export function updateStateText(node: NodeUpdate, update: NodeUpdateRequest) {
  switch (update.state) {
    case "pending":
      if (update.cancelling) return t("being cancelled");
      return node.state === "attached"
        ? t("waiting for its turn")
        : t("once it attaches");
    case "waiting":
      if (update.cancelling) return t("being cancelled");
      if (update.turns === 1) return t("waiting for 1 turn");
      return update.turns
        ? t("waiting for {count} turns", { count: update.turns })
        : t("waiting until it is idle");
    case "applying":
      return t("being updated");
    case "succeeded":
      return t("updated");
    case "failed":
      return t("failed");
    case "refused":
      return t("refused");
    case "skipped":
      return t("skipped");
    case "cancelled":
      return t("cancelled");
    case "expired":
      return t("expired");
  }
  return update.state;
}

/** Why it is so, in the person's language where the code is known. */
export function updateReason(update: NodeUpdateRequest) {
  const { code = "", reason = "" } = update;
  // What a failure says is the only thing that tells it from another.
  const said = refusalText(code);
  if (update.state === "failed" && reason) return reason;
  return said || (code === "expired" || code === "turns" ? "" : reason);
}

export function startError(error: unknown) {
  if (error instanceof UpdateRefused)
    return refusalText(error.code) || error.message;
  return errorText(error);
}

export const leftOutText = ({ name, code }: LeftOut) =>
  `${name}: ${refusalText(code) || code}`;
