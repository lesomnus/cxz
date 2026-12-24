import { useId } from "react";
import { FormField } from "@lesomnus/nox";
import { connectionName } from "#src/shared/api/hub.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./hub.module.css";

/** What is wrong with a node's name, as far as it shows before the hub is asked. */
export const nodeNameProblem = (name: string) =>
  connectionName.test(name)
    ? ""
    : t(
        "Use 1–40 lowercase letters, digits or hyphens, starting with a letter or digit.",
      );

export function NodeNameField({
  value,
  invalid,
  change,
}: {
  value: string;
  invalid: boolean;
  change: (value: string) => void;
}) {
  const id = useId();
  return (
    <>
      <FormField label={t("Name")} htmlFor={`${id}-name`}>
        <input
          id={`${id}-name`}
          value={value}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          maxLength={40}
          placeholder="my-machine"
          aria-describedby={`${id}-rule`}
          aria-invalid={invalid || undefined}
          autoFocus
          onChange={(event) => change(event.target.value)}
        />
      </FormField>
      <small id={`${id}-rule`} className={styles.hint}>
        {t("Lowercase letters, digits and hyphens.")}
      </small>
    </>
  );
}
