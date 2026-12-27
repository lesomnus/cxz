import { useEffect, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
  ValueMenu,
} from "@lesomnus/nox";
import type { HistoryPolicy } from "#gen/cxz/installation_pb";
import {
  SettingsList,
  SettingsListNote,
  SettingsRowName,
} from "#src/features/settings/components/settings-table.tsx";
import tableStyles from "#src/features/settings/components/settings-table.module.css";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import { SettingsTopicSection } from "#src/features/settings/components/settings-topic-section.tsx";
import type { Connection } from "#src/shared/api/connection.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  recordChoice,
  recordKinds,
  removesRecords,
  targetNotes,
  withRecordChoice,
} from "./record-policy";

const message = (error: unknown) => ConnectError.from(error).rawMessage;
// Failures are shown here, where somebody is looking.
const attended = errorNotificationOptions(false);

type Change = { category: string; name: string; value: string; label: string };

/** What the sessions of the selected connection's Manager record, and how much. */
export function RecordsSettings({ c }: { c: Connection }) {
  useLocale();
  const [policy, setPolicy] = useState<HistoryPolicy>();
  const [error, setError] = useState<unknown>();
  const [change, setChange] = useState<Change>();
  const [failure, setFailure] = useState("");
  const [notes, setNotes] = useState<string[]>([]);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    c.installation.retention({}, { signal, ...attended }).then(
      (value) => !signal.aborted && setPolicy(value),
      (error) => !signal.aborted && setError(error),
    );
    return () => controller.abort();
  }, [c]);

  // One from before categories would drop them without a word.
  const unsupported =
    (policy && !policy.effective.length) ||
    (!!error && ConnectError.from(error).code === Code.Unimplemented);

  async function save({ category, value }: Change) {
    setFailure("");
    try {
      // Read again: somebody else may have set another one since.
      const current = await c.installation.retention({}, attended);
      const saved = await c.installation.saveRetention(
        { retention: withRecordChoice(current, category, value) },
        attended,
      );
      setPolicy(saved);
      setNotes([
        t("Saved. Running sessions apply it at their next check."),
        ...targetNotes(saved.targets),
      ]);
      return true;
    } catch (error) {
      setFailure(message(error));
      return false;
    }
  }

  const element = useReservedHeight<HTMLElement>(
    `records ${c.baseUrl}`,
    loadState(unsupported || !!policy, error),
    510,
  );

  return (
    <SettingsTopicSection
      ref={element}
      topic="records"
      title={t("Session records")}
      summary={t(
        "What sessions of this Manager record, for all of its projects.",
      )}
    >
      {unsupported ? (
        <SettingsListNote>
          {t(
            "This Manager does not offer limits per kind of record. Update cxz there.",
          )}
        </SettingsListNote>
      ) : (
        <SettingsList
          id="record-limits"
          title={t("Kept per session")}
          summary={t(
            "One kind over its limit takes nothing from another. What a restart needs is always kept, and the provider's own files are not affected.",
          )}
        >
          {!!error && <ErrorNotice error={message(error)} local />}
          {policy?.disabled && (
            <SettingsListNote>
              {t(
                "Removal is off on this Manager, so no limit applies until it is on.",
              )}
            </SettingsListNote>
          )}
          {notes.map((note) => (
            <SettingsListNote key={note}>{note}</SettingsListNote>
          ))}
          {!policy ? (
            !error && <SettingsListNote>{t("Loading…")}</SettingsListNote>
          ) : (
            <TableSection>
              <Table
                className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
                aria-labelledby="record-limits"
                stickyHeader={false}
              >
                <colgroup>
                  <col />
                  <col className={tableStyles.decisionColumn} />
                </colgroup>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("Record")}</TableHead>
                    <TableHead>{t("Limit")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {recordKinds().map(({ category, name, detail }) => {
                    const { value, options } = recordChoice(policy, category);
                    return (
                      <TableRow key={category}>
                        <SettingsRowName name={name} detail={detail} />
                        <TableCell>
                          <ValueMenu
                            label={t("Limit of {name}", { name })}
                            value={value}
                            options={options}
                            choose={(next) => {
                              if (next === value) return;
                              setFailure("");
                              setChange({
                                category,
                                name,
                                value: next,
                                label:
                                  options.find((item) => item.value === next)
                                    ?.label ?? next,
                              });
                            }}
                          />
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </TableSection>
          )}
        </SettingsList>
      )}
      {change && policy && (
        <ConfirmationDialog
          title={t("Change what is recorded?")}
          confirmLabel={t("Change")}
          execute={() => save(change)}
          close={() => setChange(undefined)}
          failureMessage={failure || undefined}
        >
          <p>
            {change.name}: {change.label}
          </p>
          <p>
            {removesRecords(policy, change.category, change.value)
              ? t(
                  "Records over this limit are permanently removed from every session, the oldest first.",
                )
              : policy.applyToExisting || policy.disabled
                ? t("Nothing that is recorded now is removed by this.")
                : t("This limit itself removes nothing that is recorded now.")}
          </p>
          {!policy.applyToExisting && (
            <p>
              {t(
                "Sessions from before cxz had these limits have been kept without them. This applies every limit on this page to them as well: what they hold over one, the oldest first, is permanently removed. Export a session first to keep all of it.",
              )}
            </p>
          )}
        </ConfirmationDialog>
      )}
    </SettingsTopicSection>
  );
}
