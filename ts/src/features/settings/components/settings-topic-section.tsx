import type { ReactNode } from "react";
import type { SettingsTopic } from "#src/app/router.tsx";

/** One topic of the settings page: what its navigation scrolls to. */
export function SettingsTopicSection({
  topic,
  title,
  summary,
  children,
}: {
  topic: SettingsTopic;
  title: string;
  summary: string;
  children: ReactNode;
}) {
  const id = `settings-${topic}`;
  return (
    <section
      id={id}
      className="settings-editor-body"
      data-settings-topic={topic}
      aria-labelledby={`${id}-title`}
    >
      <header>
        <div>
          <h1 id={`${id}-title`}>{title}</h1>
          <small>{summary}</small>
        </div>
      </header>
      {children}
    </section>
  );
}
