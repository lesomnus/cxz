import {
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

export function resourceSource(value: ProjectResourceValue | undefined) {
  switch (value?.source) {
    case ProjectResourceSource.PROJECT:
      return t("the project");
    case ProjectResourceSource.INSTALLATION:
      return t("the installation");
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
        "The pod keeps other values until it is made again: when the project is stopped and started, or after it slept or its runtime was replaced.",
      );
    case ProjectResourcesState.NO_POD:
      return t("There is no pod now. The next one gets these values.");
    default:
      return t("Whether the pod has these values is not known.");
  }
}
