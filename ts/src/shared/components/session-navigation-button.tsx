import { forwardRef } from "react";
import type { TableLinkButtonProps } from "@lesomnus/nox";
import type { IconName } from "#src/shared/icons/icon.tsx";
import type { Session } from "#gen/cxz/session_pb";
import { useResourceRoutes } from "#src/shared/navigation/resource-route.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { AgentBrand } from "./agent-brand";
import { ResourceNavigationButton } from "./resource-navigation-button";
import styles from "./session-navigation-button.module.css";

/** Session resource cards share their identity, logo spacing and navigation. */
export const SessionNavigationButton = forwardRef<
  HTMLAnchorElement,
  Omit<
    TableLinkButtonProps,
    "variant" | "children" | "href" | "leading" | "detail" | "trailing"
  > & {
    session: Session;
    annotation?: string;
    unread?: boolean;
    navigationIcon?: IconName;
    search?: { seq?: string };
  }
>(function SessionNavigationButton(
  { session, annotation, unread = false, className = "", search, ...props },
  ref,
) {
  const { sessionLocation } = useResourceRoutes();
  const name = session.name || session.alias || session.runtimeId;
  const alias = session.alias || session.runtimeId;
  return (
    <ResourceNavigationButton
      {...props}
      {...sessionLocation(session, search?.seq)}
      ref={ref}
      data-session-navigation=""
      data-unread={unread || undefined}
      aria-description={
        unread ? t("Unread response") : props["aria-description"]
      }
      className={`${styles.button} ${className}`}
      name={name}
      alias={alias}
      annotation={annotation}
      title={annotation ? `${name}\n${alias}\n${annotation}` : name}
      leading={
        <span className={styles.logo} aria-hidden="true">
          <AgentBrand agent={session.agent} />
        </span>
      }
    />
  );
});
