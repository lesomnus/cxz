import { ValueMenu } from "@lesomnus/nox";
import type { SkillInspection } from "#gen/cxz/skill_svc_pb";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./skills.module.css";

/** What an archive has, for somebody to look at before any of it is stored. */
export function SkillArchiveView({
  found,
  busy,
  choose,
}: {
  found: SkillInspection;
  busy: boolean;
  choose: (path: string) => void;
}) {
  const { chosen, skills } = found;
  const ref =
    found.source?.body.case === "ref" ? found.source.body.value : null;
  return (
    <>
      <p className={styles.digest}>
        {t("Archive")} <code>{ref?.digest}</code>
      </p>
      {skills.length > 1 && (
        <div className={styles.pick}>
          <span>{t("Skill in the archive")}</span>
          <ValueMenu
            label={t("Skill in the archive")}
            value={chosen?.path ?? ""}
            disabled={busy}
            options={[
              ...(chosen
                ? []
                : [{ value: "", label: t("Choose one"), disabled: true }]),
              ...skills.map((skill) => ({
                value: skill.path,
                label: skill.name || skill.path,
              })),
            ]}
            choose={choose}
          />
        </div>
      )}
      {chosen && (
        <>
          <p role="status">
            {t("{name} · files: {count} · {size} KiB", {
              name: chosen.name || chosen.path,
              count: chosen.files.length,
              size: Math.ceil(
                chosen.files.reduce((sum, file) => sum + Number(file.size), 0) /
                  1024,
              ),
            })}
          </p>
          {chosen.desc && <p className={styles.hint}>{chosen.desc}</p>}
          <ul className={styles.files} aria-label={t("Files")} tabIndex={0}>
            {chosen.files.map((file) => (
              <li key={file.path}>
                <code>{file.path}</code>
                {file.executable && (
                  <span className={styles.hint}>{t("Executable")}</span>
                )}
              </li>
            ))}
          </ul>
          {!!chosen.dropped.length && (
            <p className={styles.hint}>
              {t("left out for Claude: {keys}", {
                keys: chosen.dropped.join(", "),
              })}
            </p>
          )}
          {chosen.files.some((file) => file.executable) && (
            <p className={styles.hint}>
              {t(
                "Its scripts run with the rights of a session. Add only what you trust.",
              )}
            </p>
          )}
        </>
      )}
    </>
  );
}
