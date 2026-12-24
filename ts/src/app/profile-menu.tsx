import { Icon } from "#src/shared/icons/icon.tsx";
import { useContext, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { ActionMenu } from "@lesomnus/nox";
import { ResourceIcon } from "#src/shared/navigation/resource-icon.tsx";
import { SidebarAccounts } from "#src/features/accounts/sidebar-accounts.tsx";
import { HubUserLabel } from "#src/features/hub/hub-user-label.tsx";
import { HubSession } from "./workspace-connections";
import type { Connection } from "#src/shared/api/connection.ts";
import type { Session } from "#gen/cxz/session_pb";
import { useResourceRoutes } from "#src/shared/navigation/resource-route.ts";
import { sidebarPopupGap } from "#src/shared/navigation/sidebar-popup.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import {
  clientErrors,
  type ClientErrors,
} from "#src/shared/errors/client-errors.ts";

export function ProfileMenu({
  logout,
  c,
  sessions,
  exitLabel,
  openSettings,
  errors = clientErrors(),
}: {
  logout: () => Promise<void>;
  c: Connection;
  sessions: Session[];
  exitLabel: string;
  openSettings: () => void;
  errors?: ClientErrors;
}) {
  const { accountLocation } = useResourceRoutes();
  const user = useContext(HubSession)?.user;
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  async function signOut() {
    if (busy) return;
    setBusy(true);
    try {
      await logout();
      errors.resolve("http:auth/logout");
    } catch (e) {
      errors.report("http:auth/logout", e, {
        source: "http",
        origin: { kind: "http", method: "POST", path: "/auth/logout" },
        method: "POST /auth/logout",
      });
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="profile-menu">
      <SidebarAccounts c={c} sessions={sessions} enabled={!open}>
        {(usageOpen) => (
          <ActionMenu
            open={open}
            onOpenChange={setOpen}
            label={t("Profile")}
            placement="right"
            header={user && <HubUserLabel user={user} />}
            gap={sidebarPopupGap}
            triggerClassName={`resource-link profile-trigger ${usageOpen ? "account-preview-open" : ""}`}
            triggerContent={
              <span className="profile-avatar" aria-hidden="true">
                <Icon name="profile" color="white" width="36" height="36" />
              </span>
            }
            items={[
              {
                label: t("Accounts"),
                icon: <ResourceIcon kind="accounts" />,
                run: () => void navigate(accountLocation()),
              },
              {
                label: t("Settings"),
                icon: <ResourceIcon kind="settings" />,
                run: () => {
                  openSettings();
                  void navigate({ to: "/setting/general" });
                },
              },
              {
                label: t("Logs"),
                icon: <ResourceIcon kind="logs" />,
                run: () => void navigate({ to: "/log" }),
              },
              {
                label: exitLabel,
                disabled: busy,
                icon: (
                  <Icon
                    name="sign-out"
                    width="20"
                    height="20"
                    aria-hidden="true"
                  />
                ),
                run: () => void signOut(),
              },
            ]}
          />
        )}
      </SidebarAccounts>
    </div>
  );
}
