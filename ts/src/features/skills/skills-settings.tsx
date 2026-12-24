import type { Connection } from "#src/shared/api/connection.ts";
import { SettingsTopicSection } from "#src/features/settings/components/settings-topic-section.tsx";
import { t } from "#src/shared/i18n/i18n.ts";

export function SkillsSettings(_: { c: Connection }) {
  return (
    <SettingsTopicSection
      topic="skills"
      title={t("Skills")}
      summary={t(
        "Agent Skills kept by this Manager, for its projects and sessions.",
      )}
    >
      <p className="muted">
        {t("Skills cannot be managed here yet. Use cxz skill.")}
      </p>
    </SettingsTopicSection>
  );
}
