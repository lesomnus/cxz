import type { ComponentProps, ReactNode } from "react";
import {
  NavigationPanelRoot,
  NavigationPanelHeader,
  NavigationPanelTitle,
  NavigationPanelActions,
  NavigationPanelScrollBody,
} from "@lesomnus/nox";
import { PanelScroll } from "./panel-scroll";
import styles from "./resource-panel.module.css";
export function ResourcePanel({
  title,
  headerControl,
  actions,
  children,
  className = "",
  unreadSelector,
  ...props
}: Omit<ComponentProps<"aside">, "title"> & {
  title?: ReactNode;
  headerControl?: ReactNode;
  actions?: ReactNode;
  unreadSelector?: string;
}) {
  return (
    <NavigationPanelRoot
      {...props}
      className={`resource-panel ${styles.panel} ${className}`}
    >
      <NavigationPanelHeader>
        {title && <NavigationPanelTitle>{title}</NavigationPanelTitle>}
        {headerControl && (
          <div className={styles.headerControl}>{headerControl}</div>
        )}
        {actions && <NavigationPanelActions>{actions}</NavigationPanelActions>}
      </NavigationPanelHeader>
      <NavigationPanelScrollBody
        as={PanelScroll}
        data-unread-selector={unreadSelector}
      >
        {children}
      </NavigationPanelScrollBody>
    </NavigationPanelRoot>
  );
}
