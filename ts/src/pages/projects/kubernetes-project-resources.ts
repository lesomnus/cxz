import {
  ProjectResourcesApply,
  ProjectResourcesState,
  ProjectResourceSource,
  type ProjectResourceMap,
  type ProjectResources,
  type ProjectResourceValue,
} from "#gen/cxz/project_svc_pb";
import { t } from "#src/shared/i18n/i18n.ts";

/** What a person may change. Anything else is chosen when a project is added. */
export const editableResources = ["cpu", "memory"] as const;
export type ResourceList = "requests" | "limits";
export type ResourceDraft = { own: boolean; cpu: string; memory: string };

/** The project's own values or, while it has none, those it would start from. */
export function resourceDraft(map: ProjectResourceMap | undefined) {
  const own = !!map && !map.inherited;
  const values = (own ? map.project : map?.installation) ?? {};
  return { own, cpu: values.cpu ?? "", memory: values.memory ?? "" };
}

/** What to ask for, or undefined where nothing is changed. */
export function resourceChange(
  map: ProjectResourceMap | undefined,
  draft: ResourceDraft,
) {
  const saved = resourceDraft(map);
  if (!draft.own) return saved.own ? { inherit: true } : undefined;
  const values: Record<string, string> = {};
  for (const name of editableResources) {
    const value = draft[name].trim();
    if (value) values[name] = value;
  }
  if (
    saved.own &&
    editableResources.every((name) => (values[name] ?? "") === saved[name])
  )
    return;
  return { values };
}

export type ResourceRow = {
  list: ResourceList;
  name: string;
  project?: string;
  installation?: string;
  next?: ProjectResourceValue;
  running?: string;
  /** A LimitRange of the namespace filled it in. */
  clusterSet: boolean;
};

export function resourceRows(data: ProjectResources): ResourceRow[] {
  return (["requests", "limits"] as const).flatMap((list) => {
    const map = data[list];
    const others = [
      map?.project,
      map?.installation,
      map?.effective,
      map?.running,
    ].flatMap((values) => Object.keys(values ?? {}));
    const names = new Set<string>([...editableResources, ...others.sort()]);
    return [...names].map((name) => ({
      list,
      name,
      project: map?.inherited ? undefined : map?.project[name],
      installation: map?.installation[name],
      next: map?.effective[name],
      running: map?.running[name],
      clusterSet: !!map?.clusterSet.includes(name),
    }));
  });
}

/** What decides a value, where the two maps beside it do not already say. */
export function resourceSource(value: ProjectResourceValue | undefined) {
  switch (value?.source) {
    case ProjectResourceSource.POD_TEMPLATE:
      return value.template;
    case ProjectResourceSource.LIMIT:
      return t("the limit");
    default:
      return "";
  }
}

export function resourceStateLabel(state: ProjectResourcesState) {
  switch (state) {
    case ProjectResourcesState.IN_STEP:
      return t("The pod has these values.");
    case ProjectResourcesState.DIFFERS:
      return t(
        "The pod has other values. It may be possible to give it these without a restart.",
      );
    case ProjectResourcesState.IN_PROGRESS:
      return t(
        "The pod asks for these values and its node has not given them yet.",
      );
    case ProjectResourcesState.WAITING_FOR_ROOM:
      return t(
        "The pod asks for these values, and its node has no room for them now. The node gives them once there is room. Ask for less, or replace the pod so that it can go to another node, where its volume allows that.",
      );
    case ProjectResourcesState.IMPOSSIBLE_ON_NODE:
      return t(
        "The pod's node is not able to give these values. Ask for less, or replace the pod so that it can go to another node, where its volume allows that.",
      );
    case ProjectResourcesState.REFUSED:
      return t(
        "The cluster does not allow these values, for a new pod neither. Ask for less, or have the namespace's quota, limit range or policy changed.",
      );
    case ProjectResourcesState.NO_PERMISSION:
      return t(
        "cxz may not resize pods, because its Role is from an older manifest. Apply the installation's manifests again, or replace the pod.",
      );
    case ProjectResourcesState.CLUSTER_TOO_OLD:
      return t(
        "This cluster cannot change a pod that runs, which takes Kubernetes 1.33 or later. Replace the pod.",
      );
    case ProjectResourcesState.BELOW_USE:
      return t(
        "The project uses more memory than the new limit, so the node keeps the old one and tries again. Stop what uses it, raise the limit, or replace the pod.",
      );
    case ProjectResourcesState.NEEDS_NEW_POD:
      return t(
        "The pod cannot get these values while it runs. It has to be replaced.",
      );
    case ProjectResourcesState.NO_POD:
      return t("There is no pod now. The next one gets these values.");
    default:
      return t("Whether the pod has these values is not known.");
  }
}

/** What cxz goes on doing about a pod that does not have the values. */
export function resourceApplyLabel({
  state,
  apply,
}: Pick<ProjectResources, "state" | "apply">) {
  const refused = state === ProjectResourcesState.REFUSED;
  if (apply === ProjectResourcesApply.WHEN_IDLE)
    return refused
      ? t(
          "cxz tries again from time to time. It does not replace the pod, since a new one would be refused as well.",
        )
      : t(
          "cxz replaces the pod once the project is idle, unless it gets these values before.",
        );
  if (
    apply === ProjectResourcesApply.IN_PLACE &&
    (refused ||
      state === ProjectResourcesState.DIFFERS ||
      state === ProjectResourcesState.IMPOSSIBLE_ON_NODE ||
      state === ProjectResourcesState.NO_PERMISSION ||
      state === ProjectResourcesState.CLUSTER_TOO_OLD)
  )
    return t("cxz tries again from time to time.");
  return "";
}

/** What a person can ask for now. */
export function resourceActions({
  state,
  apply,
}: Pick<ProjectResources, "state" | "apply">) {
  const settled =
    state === ProjectResourcesState.IN_STEP ||
    state === ProjectResourcesState.NO_POD ||
    state === ProjectResourcesState.UNSPECIFIED;
  // A new pod is refused where a policy refuses the values.
  const replace = !settled && state !== ProjectResourcesState.REFUSED;
  const waits = apply === ProjectResourcesApply.WHEN_IDLE;
  return {
    // The others are up to the node, or not possible for this pod.
    inPlace:
      state === ProjectResourcesState.DIFFERS ||
      state === ProjectResourcesState.IMPOSSIBLE_ON_NODE ||
      state === ProjectResourcesState.REFUSED ||
      state === ProjectResourcesState.NO_PERMISSION,
    whenIdle: replace && !waits,
    now: replace,
    cancel: !settled && waits,
  };
}
