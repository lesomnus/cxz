import type { ReactNode, Ref } from "react";
import type { SettingsTopic } from "#src/app/router.tsx";

/** One topic of the settings page: what its navigation scrolls to. */
export function SettingsTopicSection({
  topic,
  title,
  summary,
  ref,
  children,
}: {
  topic: SettingsTopic;
  title: string;
  summary: string;
  ref?: Ref<HTMLElement>;
  children: ReactNode;
}) {
  const id = `settings-${topic}`;
  return (
    <section
      ref={ref}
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
