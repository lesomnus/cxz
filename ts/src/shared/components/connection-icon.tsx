import { useContext } from "react";
import { WorkspaceInventories } from "#src/app/workspace-connections.ts";
import type { Connection } from "#src/shared/api/connection.ts";
import { useProjectConnection } from "#src/shared/api/project-connection.ts";
import { Icon, type IconProps } from "#src/shared/icons/icon.tsx";
import { useTheme } from "#src/shared/theme/theme.tsx";
import kubernetesBlack from "#src/shared/assets/brands/kubernetes-icon-black.svg";
import kubernetesWhite from "#src/shared/assets/brands/kubernetes-icon-white.svg";
import styles from "./connection-icon.module.css";

const transports = new Map<string, IconProps["name"]>([
  ["local", "connection-local"],
  ["unix", "connection-local"],
  ["ssh", "terminal"],
  ["origin", "globe"],
  ["connect", "globe"],
]);

export function ConnectionIcon({
  c,
  baseUrl,
  backend,
  transport = "origin",
}: {
  c: Connection;
  baseUrl?: string;
  backend?: string;
  transport?: string;
}) {
  const theme = useTheme();
  const catalog = useContext(WorkspaceInventories)?.find(
    ({ connection }) => connection.baseUrl === baseUrl,
  );
  const lookup = !catalog && backend === undefined ? baseUrl : undefined;
  const { data, error } = useProjectConnection(c, lookup, {
    cached: true,
  });
  const projectBackend =
    backend ??
    (catalog
      ? catalog.projectBackend
      : data?.baseUrl === lookup
        ? data?.backend
        : undefined);
  if (baseUrl && projectBackend === undefined && (catalog || !error))
    return (
      <span
        className={styles.brand}
        aria-hidden="true"
        data-connection-icon-pending=""
      />
    );
  if (projectBackend === "kubernetes")
    return (
      <img
        alt=""
        src={theme === "light" ? kubernetesBlack : kubernetesWhite}
        className={styles.brand}
        data-icon="connection-kubernetes"
      />
    );
  const name =
    projectBackend === "docker"
      ? "connection-docker"
      : (transports.get(transport) ?? "connection-gateway");
  return <Icon name={name} size="var(--ui-icon-size-small)" />;
}
