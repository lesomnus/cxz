import type { Connection } from "#src/shared/api/connection.ts";
import { SettingsTopicSection } from "#src/features/settings/components/settings-topic-section.tsx";
import { t } from "#src/shared/i18n/i18n.ts";

export function McpSettings(_: { c: Connection }) {
  return (
    <SettingsTopicSection
      topic="mcp"
      title={t("MCP servers")}
      summary={t("MCP servers registered at this Manager, for its projects.")}
    >
      <p className="muted">
        {t("MCP servers cannot be managed here yet. Use cxz mcp.")}
      </p>
    </SettingsTopicSection>
  );
}
