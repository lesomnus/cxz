import { useCallback, useContext, useMemo } from "react";
import { useHubPoll } from "#src/features/hub/use-hub-poll.ts";
import { ConnectionScope, HubSession } from "#src/app/workspace-connections.ts";
import { useRouteConnections } from "#src/app/router.tsx";
import { HubError } from "#src/shared/api/hub.ts";
import {
  HubSkills,
  type HubSkillList,
  type HubSkillStatus,
} from "#src/shared/api/hub-skills.ts";

const EVERY_MS = 5_000;

/** The skills of a list that the hub brings to a node, and how each is there. */
export function heldAt(list: HubSkillList, node: string) {
  return new Map<string, HubSkillStatus>(
    list.skills.flatMap((skill) =>
      skill.nodes
        .filter((at) => at.node === node)
        .map((at): [string, HubSkillStatus] => [skill.name, at.status]),
    ),
  );
}

/**
 * What the hub keeps at the connection being looked at. A node does not know
 * which of its skills came from a hub, so the hub this page came from is asked;
 * a page the node served itself has nobody to ask.
 */
export function useHubHold() {
  const session = useContext(HubSession);
  const scope = useContext(ConnectionScope);
  const connection = useRouteConnections().find(
    ({ handle }) => handle === scope,
  );
  const node =
    session && connection?.entry?.transport === "gateway"
      ? connection.id
      : undefined;
  const api = useMemo(() => new HubSkills(location.origin), []);
  const ask = useCallback(
    async (signal: AbortSignal) => (node ? api.list(signal) : undefined),
    [api, node],
  );
  const { value: list } = useHubPoll(ask, EVERY_MS, (error) => {
    if (error instanceof HubError && error.status === 401) session?.signedOut();
  });
  const held = useMemo(
    () => (list && node ? heldAt(list, node) : undefined),
    [list, node],
  );
  return { node: !!node, held };
}
