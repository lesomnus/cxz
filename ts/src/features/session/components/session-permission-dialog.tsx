import { useState } from "react";
import { FormField, ValueMenu } from "@lesomnus/nox";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import {
  permissionModeLabel,
  type PermissionMode,
} from "#src/features/session/model/session-permission.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";

/** Choose who answers this session's permission requests. */
export function SessionPermissionDialog({
  mode,
  available,
  change,
  close,
}: {
  /** The saved policy, followed live; another client may change it meanwhile. */
  mode: string;
  /** Whether the session is in a state that accepts a change. */
  available: boolean;
  change: (mode: PermissionMode) => Promise<boolean>;
  close: () => void;
}) {
  useLocale();
  const [selection, select] = useState<PermissionMode>();
  const chosen = selection ?? mode;
  return (
    <ConfirmationDialog
      title={t("Permission mode")}
      confirmLabel={
        chosen === "full" && mode !== "full"
          ? t("Allow full control")
          : t("Change")
      }
      close={close}
      failureMessage={t(
        "Could not confirm the change. The session keeps its saved mode; check it before retrying.",
      )}
      confirmDisabled={!available || !selection || selection === mode}
      execute={() => (selection ? change(selection) : false)}
    >
      <p>
        {t(
          "Applies to this session only. The policy is saved with the session and stays in force while every client is closed.",
        )}
      </p>
      <p>
        {t("Saved mode: {mode}", { mode: permissionModeLabel(mode) ?? "—" })}
      </p>
      <FormField label={t("Permission mode")}>
        <ValueMenu
          label={t("Permission mode")}
          value={chosen}
          disabled={!available}
          options={(["ask", "full"] as const).map((value) => ({
            value,
            label: permissionModeLabel(value)!,
            description:
              value === "ask"
                ? t("You allow or deny each request")
                : t("Requests are approved automatically"),
          }))}
          choose={(value) => select(value as PermissionMode)}
        />
      </FormField>
      {!available && (
        <p role="status">
          {t(
            "The permission mode can only be changed while the session is running. Start or resume it first.",
          )}
        </p>
      )}
      {chosen === "full" && (
        <p>
          {t(
            "Tool, command, file and permission requests are approved without asking you, including any that are waiting now. A decision already sent cannot be taken back.",
          )}
        </p>
      )}
      <p className="muted">
        {t(
          "Questions and unknown request types always need a person, in either mode. The agent's own sandbox settings do not change.",
        )}
      </p>
    </ConfirmationDialog>
  );
}
