import { useWorkspaceConnection } from "#src/app/workspace-connections.ts";
import type { Connection } from "#src/shared/api/connection.ts";
import { useProjectBackend } from "#src/shared/api/project-backend.ts";
import { Icon, type IconProps } from "#src/shared/icons/icon.tsx";
import { useTheme } from "#src/shared/theme/theme.tsx";
import kubernetesBlack from "#src/shared/assets/brands/kubernetes-icon-black.svg?inline";
import kubernetesWhite from "#src/shared/assets/brands/kubernetes-icon-white.svg?inline";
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
  transport = "origin",
}: {
  c: Connection;
  baseUrl?: string;
  transport?: string;
}) {
  const theme = useTheme();
  const backend = useProjectBackend(useWorkspaceConnection(c, baseUrl));
  if (baseUrl && (backend.status === "idle" || backend.status === "loading"))
    return (
      <span
        className={styles.brand}
        aria-hidden="true"
        data-connection-icon-pending=""
      />
    );
  const kind = backend.status === "ready" ? backend.kind : undefined;
  if (kind === "kubernetes")
    return (
      <img
        alt=""
        src={theme === "light" ? kubernetesBlack : kubernetesWhite}
        className={styles.brand}
        data-icon="connection-kubernetes"
      />
    );
  const name =
    kind === "docker"
      ? "connection-docker"
      : (transports.get(transport) ?? "connection-gateway");
  return <Icon name={name} size="var(--ui-icon-size-small)" />;
}
