import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { Icon } from "#src/shared/icons/icon.tsx";
import { controlCharacters } from "#src/shared/content/control-characters.tsx";
import {
  t,
  translateKnown,
  languages,
  localeStore,
  resolveLocale,
  type Locale,
} from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { voiceLanguages } from "#src/shared/browser/voice-language.ts";
import { browserSpeechLanguage } from "#src/shared/browser/speech-language.ts";
import { Button, Section, SectionGroup } from "@lesomnus/nox";
import { ResourcePage } from "#src/shared/components/resource-layout.tsx";
import { PanelScroll } from "#src/shared/components/panel-scroll.tsx";
import { ToolbarIconButton } from "#src/shared/components/toolbar-icon-button.tsx";
import {
  SettingsContent,
  SettingsToolbar,
} from "#src/features/settings/components/settings-content.tsx";
import pageStyles from "#src/shared/components/resource-page.module.css";
import {
  useSettings,
  useEditorSettings,
} from "#src/shared/settings/settings.ts";
import {
  defaultEditorSettings,
  editorKeys,
  MAX_SETTINGS_BYTES,
  palettes,
  paletteVariables,
  resolveEditorSettings,
  parseSettings,
  type EditorScope,
  type FontFamilySetting,
} from "#src/shared/settings/editor-settings.ts";
import { SettingField } from "@lesomnus/nox";
import { ValueMenu } from "@lesomnus/nox";
import { FontFamilyControl } from "#src/features/settings/components/font-family-control.tsx";
import { SettingSlider } from "@lesomnus/nox";
import { SegmentedControl } from "@lesomnus/nox";
import { Switch } from "@lesomnus/nox";
import { resolveTerminalSettings } from "#src/shared/settings/terminal-settings.ts";
import { useTheme, resolveTheme } from "#src/shared/theme/theme.tsx";
import {
  SourceEditor,
  type SourceEditorHandle,
} from "#src/shared/editor/source-editor.tsx";

import type { SettingsTopic } from "#src/app/router.tsx";
import type { Connection } from "#src/shared/api/connection.ts";
import type { Session } from "#gen/cxz/session_pb";
import { AuxiliarySettings } from "#src/features/auxiliary/auxiliary-settings.tsx";
import { SkillsSettings } from "#src/features/skills/skills-settings.tsx";
import { RecordsSettings } from "#src/features/records/records-settings.tsx";
import { McpSettings } from "#src/features/mcp/mcp-settings.tsx";
import { InstallationSettings } from "#src/features/settings/components/installation-settings.tsx";
import { useSettingsNavigation } from "#src/features/settings/components/use-settings-navigation.ts";
import {
  ConnectionsSettings,
  type SettingsConnections,
} from "#src/features/settings/components/connections-settings.tsx";

const fields = {
  fontFamily: {
    label: "Font family",
    description: "Font used for editor text and line numbers",
  },
  indentSize: {
    label: "Indentation size",
    description: "Spaces inserted with Tab or removed with Shift+Tab",
  },
  insertSpaces: {
    label: "Tab input",
    description: "Choose spaces or a real tab character",
    choices: [
      ["true", "Spaces"],
      ["false", "Tab character"],
    ],
  },
  tabSize: {
    label: "Tab display width",
    description: "Columns used to display a real tab character",
  },
  colorPalette: {
    label: "Color palette",
    description: "Syntax highlighting colors",
    choices: Object.entries(palettes).map(([key, palette]) => [
      key,
      palette.label,
    ]),
  },
};

export function SettingsPage({
  c,
  sessions = [],
  fileOpen,
  setFileOpen,
  topic,
  connections,
}: {
  c: Connection;
  sessions?: Session[];
  fileOpen: boolean;
  setFileOpen: (open: boolean) => void;
  topic: SettingsTopic;
  connections?: SettingsConnections;
}) {
  const navigation = useSettingsNavigation(
    topic,
    () => setFileOpen(false),
    c.inProcess,
  );
  const locale = useLocale();
  const theme = useTheme();
  const { store, snapshot } = useSettings();
  const globalEditor = useEditorSettings();
  const sessionEditor = useEditorSettings("session");
  const voiceLanguage =
    typeof snapshot.document["voice.language"] === "string"
      ? (snapshot.document["voice.language"] as string)
      : undefined;
  const voiceOptions = [
    {
      value: "browser",
      label: `${t("Browser language")} · ${browserSpeechLanguage()}`,
    },
    ...voiceLanguages.map(([value, label]) => ({ value, label })),
  ];
  if (
    voiceLanguage &&
    !voiceOptions.some((option) => option.value === voiceLanguage)
  ) {
    voiceOptions.push({
      value: voiceLanguage,
      label:
        new Intl.DisplayNames(locale.locale, { type: "language" }).of(
          voiceLanguage,
        ) || voiceLanguage,
    });
  }
  const savedLanguage = resolveLocale(snapshot.document["ui.language"]);
  const [applying, setApplying] = useState(false);
  const area = useRef<HTMLElement>(null);
  const filePane = useRef<HTMLElement>(null);
  const fileInput = useRef<SourceEditorHandle>(null);
  const [wide, setWide] = useState(false);
  const [draft, setDraft] = useState(snapshot.raw);
  const baseline = useRef(snapshot.raw);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [tabMovesFocus, setTabMovesFocus] = useState(false);
  const upload = useRef<HTMLInputElement>(null);
  const global = resolveEditorSettings(snapshot.document);
  useLayoutEffect(() => {
    function resize(width: number) {
      const next = width >= 1600;
      // Keep a focused JSON editor available when the side pane folds away.
      if (!next && filePane.current?.contains(document.activeElement))
        setFileOpen(true);
      setWide(next);
    }
    resize(area.current!.clientWidth);
    const observer = new ResizeObserver(([entry]) =>
      resize(entry.contentRect.width),
    );
    observer.observe(area.current!);
    return () => observer.disconnect();
  }, [setFileOpen]);
  useLayoutEffect(() => {
    if (fileOpen && !wide) fileInput.current?.focus();
  }, [fileOpen, wide]);
  useEffect(() => {
    if (draft === baseline.current) {
      baseline.current = snapshot.raw;
      setDraft(snapshot.raw);
    }
  }, [snapshot.raw]);
  const dirty = draft !== baseline.current;
  const stale = baseline.current !== snapshot.raw;
  const jsonVisible = wide || fileOpen;
  const feedback = (
    <>
      {(error || snapshot.error) && (
        <ErrorNotice error={error || snapshot.error} />
      )}
    </>
  );
  function update(key: string, value: unknown) {
    try {
      store.set(key, value);
      setError("");
      setMessage("Saved.");
    } catch (error) {
      setError(String(error));
    }
  }
  function reload() {
    baseline.current = snapshot.raw;
    setDraft(snapshot.raw);
    setError("");
    setMessage("");
  }
  async function save(raw = draft) {
    const expected = baseline.current;
    try {
      await localeStore.prepare(
        resolveLocale(parseSettings(raw)["ui.language"]),
      );
      store.save(raw, expected);
      baseline.current = raw;
      setError("");
      setMessage("Saved.");
    } catch (error) {
      setError(String(error));
    }
  }
  async function applyLanguage(language: Locale) {
    setApplying(true);
    setError("");
    setMessage("");
    try {
      await localeStore.prepare(language);
      if (
        resolveLocale(store.snapshot().document["ui.language"]) !==
        savedLanguage
      )
        throw new Error(
          t("Settings have changed. Reload the saved file before editing."),
        );
      store.set("ui.language", language);
      setMessage("Language applied.");
    } catch (error) {
      setError(
        t(
          "Unable to apply the language. Your previous language and saved settings are unchanged.",
        ) +
          " " +
          String(error),
      );
    } finally {
      setApplying(false);
    }
  }
  function group(scope: EditorScope) {
    const resolved = scope === "session" ? sessionEditor : globalEditor;
    const prefix = scope === "session" ? "session.editor." : "editor.";
    const title =
      scope === "session" ? t("Session editor") : t("Global editor");
    return (
      <Section className="settings-group" aria-label={title}>
        <h2>{title}</h2>
        <p className="muted">
          {scope === "session"
            ? t(
                "Unset values inherit global editor settings. These settings also apply to question answers.",
              )
            : t("Default settings shared by browser file views and editors.")}
        </p>
        <fieldset disabled={!snapshot.valid}>
          {editorKeys.map((key) => {
            const name = prefix + key;
            const hasValue = Object.hasOwn(snapshot.document, name);
            const inherited =
              scope === "session" ? global[key] : defaultEditorSettings[key];
            return (
              <SettingField
                key={key}
                title={translateKnown(fields[key].label)}
                settingId={name}
                summary={translateKnown(fields[key].description)}
                controlInset={
                  key === "fontFamily" ||
                  key === "colorPalette" ||
                  key === "insertSpaces"
                    ? "var(--ui-menu-item-padding-inline)"
                    : undefined
                }
                details={
                  key === "fontFamily"
                    ? t(
                        "Browser monospace follows your browser's fixed-width font preference. Custom fonts use local font families. Google Fonts are downloaded on demand and cached by your browser.",
                      )
                    : undefined
                }
              >
                {key === "fontFamily" ? (
                  <FontFamilyControl
                    label={`${title} ${translateKnown(fields[key].label)}`}
                    value={
                      hasValue
                        ? (snapshot.document[name] as FontFamilySetting)
                        : undefined
                    }
                    inherited={
                      scope === "session"
                        ? ((snapshot.document["editor.fontFamily"] as
                            | FontFamilySetting
                            | undefined) ?? defaultEditorSettings.fontFamily)
                        : defaultEditorSettings.fontFamily
                    }
                    disabled={!snapshot.valid}
                    onChange={(value) => update(name, value)}
                  />
                ) : key === "indentSize" || key === "tabSize" ? (
                  <SettingSlider
                    allowCustomValue
                    customMax={16}
                    label={`${title} ${translateKnown(fields[key].label)}`}
                    value={
                      hasValue ? Number(snapshot.document[name]) : undefined
                    }
                    inherited={Number(inherited)}
                    disabled={!snapshot.valid}
                    onChange={(value) => update(name, value)}
                  />
                ) : key === "insertSpaces" ? (
                  <SegmentedControl
                    label={`${title} ${translateKnown(fields[key].label)}`}
                    value={hasValue ? String(snapshot.document[name]) : ""}
                    disabled={!snapshot.valid}
                    options={[
                      {
                        value: "",
                        label: `↺ ${translateKnown(inherited ? "Spaces" : "Tab character")}`,
                        muted: true,
                      },
                      ...fields[key].choices.map(([value, label]) => ({
                        value,
                        label: translateKnown(label),
                      })),
                    ]}
                    onChange={(value) =>
                      update(name, value === "" ? undefined : value === "true")
                    }
                  />
                ) : (
                  <ValueMenu
                    label={`${title} ${translateKnown(fields[key].label)}`}
                    value={hasValue ? String(snapshot.document[name]) : ""}
                    disabled={!snapshot.valid}
                    options={[
                      {
                        value: "",
                        label: translateKnown(
                          palettes[inherited as keyof typeof palettes].label,
                        ),
                        muted: true,
                      },
                      ...fields[key].choices.map(([value, label]) => ({
                        value,
                        label: translateKnown(label),
                      })),
                    ]}
                    choose={(value) => update(name, value || undefined)}
                  />
                )}
              </SettingField>
            );
          })}
        </fieldset>
        <small>{t("Current preview")}</small>
        <pre
          className="settings-preview"
          style={{
            fontFamily: resolved.fontFamily,
            tabSize: resolved.tabSize,
            ...paletteVariables(resolved.colorPalette, theme),
          }}
        >
          <code className="editor-code-line">
            <span className="hljs-comment">
              {controlCharacters(`// ${title}`)}
            </span>
            {controlCharacters("\n")}
            <span className="hljs-keyword">function</span>
            {controlCharacters(" ")}
            <span className="hljs-title">example</span>
            {controlCharacters(
              `() {\n${resolved.insertSpaces ? " ".repeat(resolved.indentSize) : "\t"}`,
            )}
            <span className="hljs-keyword">return</span>
            {controlCharacters(" ")}
            <span className="hljs-string">"hello"</span>
            {controlCharacters(";\n}")}
          </code>
        </pre>
      </Section>
    );
  }
  return (
    <ResourcePage
      className="settings-page"
      ref={area}
      data-wide={wide}
      aria-label={t("Settings")}
    >
      <SettingsToolbar
        navigation={navigation}
        aria-label={t("Settings")}
        actions={
          !wide && (
            <ToolbarIconButton
              icon="settings-file"
              label={t("Edit settings.json")}
              aria-pressed={fileOpen}
              aria-controls="settings-file-editor"
              onClick={() => setFileOpen(!fileOpen)}
            />
          )
        }
      >
        <span className="muted" role="status">
          {message && translateKnown(message)}
        </span>
      </SettingsToolbar>
      <div className="settings-split">
        <PanelScroll
          id="settings-form"
          role="region"
          viewportRef={navigation.viewport}
          className="settings-form-pane"
          contentClassName={pageStyles.contentPadding}
          aria-label={t("Settings")}
          hidden={!wide && fileOpen}
        >
          <SettingsContent navigation={navigation}>
            {!jsonVisible && feedback}
            <section
              id="settings-general"
              className="settings-editor-body"
              data-settings-topic="general"
              aria-labelledby="settings-general-title"
            >
              <header>
                <div>
                  <h1 id="settings-general-title">{t("General")}</h1>
                  <small>
                    {t(
                      "Appearance, language, and terminal behavior for this browser.",
                    )}
                  </small>
                </div>
              </header>
              <div className="settings-editor-groups">
                <>
                  <SectionGroup>
                    <Section
                      className="settings-group"
                      aria-label={t("Appearance")}
                    >
                      <h2>{t("Appearance")}</h2>
                      <fieldset disabled={!snapshot.valid || applying}>
                        <SettingField
                          title={t("Language")}
                          settingId="ui.language"
                          controlInset="var(--ui-menu-item-padding-inline)"
                          details={t(
                            "Language changes apply to this browser. Conversation content and code are preserved.",
                          )}
                        >
                          <ValueMenu
                            label={t("Display language")}
                            value={savedLanguage}
                            muted={
                              !Object.hasOwn(
                                snapshot.document,
                                "ui.language",
                              ) && savedLanguage === "en"
                            }
                            options={languages.map(({ id, name }) => ({
                              value: id,
                              label: name,
                            }))}
                            disabled={!snapshot.valid || applying}
                            choose={(value) => applyLanguage(value as Locale)}
                          />
                        </SettingField>
                      </fieldset>
                      <fieldset disabled={!snapshot.valid}>
                        <SettingField
                          title={t("Theme")}
                          settingId="ui.theme"
                          controlInset="var(--ui-menu-item-padding-inline)"
                        >
                          <SegmentedControl
                            label={t("Theme")}
                            iconOnly
                            value={resolveTheme(snapshot.document["ui.theme"])}
                            options={[
                              {
                                value: "light",
                                label: t("Light"),
                                icon: <Icon name="theme-light" />,
                              },
                              {
                                value: "dark",
                                label: t("Dark"),
                                icon: <Icon name="theme-dark" />,
                                muted: !Object.hasOwn(
                                  snapshot.document,
                                  "ui.theme",
                                ),
                              },
                              {
                                value: "system",
                                label: t("System"),
                                icon: <Icon name="theme-system" />,
                              },
                            ]}
                            disabled={!snapshot.valid}
                            onChange={(value) => update("ui.theme", value)}
                          />
                        </SettingField>
                      </fieldset>
                    </Section>
                  </SectionGroup>
                  <SectionGroup>
                    <Section
                      className="settings-group"
                      aria-label={t("Terminal settings")}
                    >
                      <h2>{t("Terminal")}</h2>
                      <fieldset disabled={!snapshot.valid}>
                        <SettingField
                          title={t("Copy on selection")}
                          settingId="terminal.copyOnSelect"
                          controlPlacement="inline"
                          summary={t(
                            "Automatically copy selected terminal text.",
                          )}
                          details={t(
                            "Dragging copies the final selection when you release the pointer. A notice confirms when clipboard access succeeds.",
                          )}
                        >
                          <Switch
                            label={t("Copy on selection")}
                            checked={
                              resolveTerminalSettings(snapshot.document)
                                .copyOnSelect
                            }
                            disabled={!snapshot.valid}
                            onChange={(checked) =>
                              update("terminal.copyOnSelect", checked)
                            }
                          />
                        </SettingField>
                      </fieldset>
                    </Section>
                    <Section
                      className="settings-group"
                      aria-label={t("Voice input")}
                    >
                      <h2>{t("Voice input")}</h2>
                      <SettingField
                        title={t("Voice language")}
                        settingId="voice.language"
                        controlInset="var(--ui-menu-item-padding-inline)"
                        summary={t(
                          "Use your browser's language by default, or choose a recognition language.",
                        )}
                      >
                        <ValueMenu
                          label={t("Voice language")}
                          value={voiceLanguage || "browser"}
                          options={voiceOptions}
                          muted={!voiceLanguage}
                          disabled={!snapshot.valid}
                          choose={(value) =>
                            update(
                              "voice.language",
                              value === "browser" ? undefined : value,
                            )
                          }
                        />
                      </SettingField>
                      <SettingField
                        title={t("Force local recognition")}
                        settingId="voice.processLocally"
                        controlPlacement="inline"
                        summary={t(
                          "Require speech recognition on this device.",
                        )}
                        details={t(
                          "Requires browser support and an installed language pack. If unavailable, voice input stops instead of using a cloud service.",
                        )}
                      >
                        <Switch
                          label={t("Force local recognition")}
                          checked={
                            snapshot.document["voice.processLocally"] === true
                          }
                          disabled={!snapshot.valid}
                          onChange={(checked) =>
                            update("voice.processLocally", checked)
                          }
                        />
                      </SettingField>
                    </Section>
                    <Section
                      className="settings-group"
                      aria-label={t("Notifications")}
                    >
                      <h2>{t("Notifications")}</h2>
                      <SettingField
                        title={t("Notification sounds")}
                        settingId="notifications.sound"
                        controlPlacement="inline"
                        summary={t(
                          "Play a sound when a response finishes or a new question arrives.",
                        )}
                        details={t(
                          "Sounds become available after interacting with the page. Tab indicators do not request notification permission.",
                        )}
                      >
                        <Switch
                          label={t("Notification sounds")}
                          checked={
                            snapshot.document["notifications.sound"] !== false
                          }
                          disabled={!snapshot.valid}
                          onChange={(checked) =>
                            update("notifications.sound", checked)
                          }
                        />
                      </SettingField>
                    </Section>
                  </SectionGroup>
                </>
              </div>
            </section>
            <section
              id="settings-editor"
              className="settings-editor-body"
              data-settings-topic="editor"
              aria-labelledby="settings-editor-title"
            >
              <header>
                <div>
                  <h1 id="settings-editor-title">{t("Editor")}</h1>
                  <small>
                    {t("Editor changes are saved immediately in this browser.")}
                  </small>
                </div>
              </header>
              <div className="settings-editor-groups">
                <SectionGroup>{group("global")}</SectionGroup>
                <SectionGroup>{group("session")}</SectionGroup>
              </div>
            </section>
            <section
              id="settings-auxiliary"
              className="settings-editor-body"
              data-settings-topic="auxiliary"
              aria-labelledby="settings-auxiliary-title"
            >
              <header>
                <div>
                  <h1 id="settings-auxiliary-title">{t("Auxiliary AI")}</h1>
                  <small>
                    {t(
                      "Configure server-side helpers. Changes are saved to this server, separately from settings.json.",
                    )}
                  </small>
                </div>
              </header>
              <AuxiliarySettings c={c} sessions={sessions} />
            </section>
            {navigation.available("skills") && (
              <SkillsSettings key={`skills:${c.clientId}`} c={c} />
            )}
            <McpSettings key={`mcp:${c.clientId}`} c={c} />
            {navigation.available("records") && (
              <RecordsSettings key={`records:${c.clientId}`} c={c} />
            )}
            <InstallationSettings key={`installation:${c.clientId}`} c={c} />
            <ConnectionsSettings
              key={c.clientId}
              c={c}
              connections={connections}
            />
          </SettingsContent>
        </PanelScroll>
        <aside
          id="settings-file-editor"
          className="settings-file-pane"
          aria-label={t("Settings file editor")}
          ref={filePane}
          hidden={!jsonVisible}
        >
          <section className="settings-file">
            <header>
              <div>
                <h2>settings.json{dirty ? t(" · Modified") : ""}</h2>
                <small>{t("Settings file for this browser")}</small>
              </div>
            </header>
            {jsonVisible && feedback}
            {stale && (
              <p role="alert">
                {t(
                  "The saved settings file has changed. Your draft was preserved. Reload before saving.",
                )}
              </p>
            )}
            <SourceEditor
              ref={fileInput}
              value={draft}
              path="settings.json"
              ariaLabel="settings.json"
              active={jsonVisible}
              onChange={(value) => {
                setDraft(value);
                setMessage("");
              }}
              onSave={save}
              onTabFocusChange={setTabMovesFocus}
            />
            <div className="settings-file-actions">
              <Button disabled={!dirty || stale} onClick={() => save()}>
                {t("Save")}
              </Button>
              <Button onClick={reload}>{t("Reload saved file")}</Button>
              <Button
                onClick={() => {
                  const url = URL.createObjectURL(
                    new Blob([snapshot.raw], { type: "application/json" }),
                  );
                  const link = document.createElement("a");
                  link.href = url;
                  link.download = "settings.json";
                  link.click();
                  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
                }}
              >
                {t("Export")}
              </Button>
              <Button onClick={() => upload.current!.click()}>
                {t("Import")}
              </Button>
            </div>
            <footer>
              <span>{t("JSON · Ctrl+Enter: Save")}</span>
              <span>
                {t("Ctrl+M: Tab moves focus")}{" "}
                {tabMovesFocus ? t("on") : t("off")}
              </span>
            </footer>
            <input
              ref={upload}
              hidden
              type="file"
              accept=".json,application/json"
              aria-label={t("settings.json Import")}
              onChange={async (event) => {
                const file = event.target.files?.[0];
                event.target.value = "";
                if (!file) return;
                try {
                  if (file.size > MAX_SETTINGS_BYTES)
                    throw new Error(t("Settings files are limited to 1 MiB."));
                  const raw = await file.text();
                  await localeStore.prepare(
                    resolveLocale(parseSettings(raw)["ui.language"]),
                  );
                  store.save(raw);
                  baseline.current = raw;
                  setDraft(raw);
                  setError("");
                  setMessage("Imported settings saved.");
                } catch (error) {
                  setError(String(error));
                }
              }}
            />
          </section>
        </aside>
      </div>
    </ResourcePage>
  );
}
