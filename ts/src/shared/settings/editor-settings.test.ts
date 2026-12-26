import { expect, it } from "vitest";
import {
  defaultEditorSettings,
  parseSettings,
  resolveEditorSettings,
} from "./editor-settings";
import { startingModel } from "./session-settings";
import { SettingsStore } from "./settings-store";
import { resolveTerminalSettings } from "./terminal-settings";

function fixture(raw: string | null = null) {
  let file = raw;
  const storage = {
    getItem: () => file,
    setItem: (_key: string, value: string) => {
      file = value;
    },
  };
  return { store: new SettingsStore(storage), storage, file: () => file };
}
it("persists voice language with other settings and rejects invalid language tags", () => {
  const { store, file } = fixture('{"editor.tabSize":4}');
  store.set("voice.language", "ja-JP");
  expect(JSON.parse(file()!)).toEqual({
    "editor.tabSize": 4,
    "voice.language": "ja-JP",
  });
  expect(
    new SettingsStore({ getItem: () => file(), setItem: () => {} }).snapshot()
      .document["voice.language"],
  ).toBe("ja-JP");
  for (const language of [
    null,
    false,
    0,
    "",
    "not_a_locale",
    [],
    "a".repeat(65),
  ])
    expect(() => store.set("voice.language", language)).toThrow(
      "valid language tag",
    );
  expect(store.snapshot().document["voice.language"]).toBe("ja-JP");
  store.set("voice.language", undefined);
  expect(JSON.parse(file()!)).toEqual({ "editor.tabSize": 4 });
});
it("keeps a starting model per agent and rejects what the manager would", () => {
  const { store, file } = fixture();
  store.set("session.defaultModel.claude", "opus");
  store.set("session.defaultModel.codex", "gpt-6.1");
  const starting = (agent: string) =>
    startingModel(store.snapshot().document, agent, "shared");
  expect(starting("claude")).toEqual({ model: "opus", from: "browser" });
  expect(starting("codex")).toEqual({ model: "gpt-6.1", from: "browser" });
  expect(starting("other")).toEqual({ model: "shared", from: "installation" });
  // The provider's own default is a choice too, over the installation's.
  store.set("session.defaultModel.claude", "");
  expect(starting("claude")).toEqual({ model: "", from: "browser" });
  for (const model of ["two words", "-flag", "가".repeat(67), 1, null])
    expect(() => store.set("session.defaultModel.claude", model)).toThrow(
      "model ID",
    );
  store.set("session.defaultModel.claude", undefined);
  expect(starting("claude")).toEqual({ model: "shared", from: "installation" });
  expect(JSON.parse(file()!)).toEqual({
    "session.defaultModel.codex": "gpt-6.1",
  });
});
it("persists local recognition as a boolean without changing other settings", () => {
  const { store, file } = fixture('{"voice.language":"ko-KR"}');
  store.set("voice.processLocally", true);
  expect(JSON.parse(file()!)).toEqual({
    "voice.language": "ko-KR",
    "voice.processLocally": true,
  });
  expect(
    new SettingsStore({ getItem: () => file(), setItem: () => {} }).snapshot()
      .document["voice.processLocally"],
  ).toBe(true);
  for (const value of [null, 0, "true", []])
    expect(() => store.set("voice.processLocally", value)).toThrow(
      "Enter true or false",
    );
  expect(store.snapshot().document["voice.processLocally"]).toBe(true);
  store.set("voice.processLocally", false);
  expect(store.snapshot().document["voice.processLocally"]).toBe(false);
});
it("persists terminal copy preferences in the settings file and rejects non-booleans", () => {
  const { store, file } = fixture('{"future":true}');
  expect(resolveTerminalSettings(store.snapshot().document).copyOnSelect).toBe(
    true,
  );
  store.set("terminal.copyOnSelect", false);
  expect(JSON.parse(file()!)).toEqual({
    future: true,
    "terminal.copyOnSelect": false,
  });
  expect(
    resolveTerminalSettings(
      new SettingsStore({ getItem: () => file(), setItem: () => {} }).snapshot()
        .document,
    ).copyOnSelect,
  ).toBe(false);
  for (const value of [null, 0, "false", []]) {
    expect(() => store.set("terminal.copyOnSelect", value)).toThrow(
      "Enter true or false",
    );
  }
  expect(resolveTerminalSettings(store.snapshot().document).copyOnSelect).toBe(
    false,
  );
  store.set("terminal.copyOnSelect", undefined);
  expect(resolveTerminalSettings(store.snapshot().document).copyOnSelect).toBe(
    true,
  );
  expect(JSON.parse(file()!)).toEqual({ future: true });
});
it("inherits each missing session field independently, including explicit false", () => {
  const document = parseSettings(
    '{"editor.indentSize":4,"editor.insertSpaces":true,"editor.tabSize":8,"editor.colorPalette":"warm","session.editor.insertSpaces":false,"session.editor.tabSize":2}',
  );
  expect(resolveEditorSettings(document)).toEqual({
    indentSize: 4,
    insertSpaces: true,
    tabSize: 8,
    colorPalette: "warm",
    fontFamily: defaultEditorSettings.fontFamily,
    wordWrap: false,
    showControlCharacters: false,
  });
  expect(resolveEditorSettings(document, "session")).toEqual({
    indentSize: 4,
    insertSpaces: false,
    tabSize: 2,
    colorPalette: "warm",
    fontFamily: defaultEditorSettings.fontFamily,
    wordWrap: false,
    showControlCharacters: false,
  });
  expect(resolveEditorSettings({})).toEqual(defaultEditorSettings);
});
it("resolves Monaco display options independently of composer preferences", () => {
  const document = parseSettings(
    JSON.stringify({
      "editor.wordWrap": true,
      "editor.showControlCharacters": true,
      "composer.wordWrap": false,
      "composer.showControlCharacters": false,
    }),
  );
  expect(resolveEditorSettings(document)).toMatchObject({
    wordWrap: true,
    showControlCharacters: true,
  });
});
it("validates known settings and retains unknown future keys in a flat JSON object", () => {
  for (const raw of [
    "[]",
    "null",
    "{",
    '{"editor.tabSize":0}',
    '{"session.editor.indentSize":17}',
    '{"editor.tabSize":1.5}',
    '{"editor.insertSpaces":"false"}',
    '{"editor.colorPalette":"unknown"}',
    '{"editor.fontFamily":42}',
    '{"session.editor.fontFamily":"  "}',
  ])
    expect(() => parseSettings(raw)).toThrow();
  const { store, file } = fixture(
    '{"future":{"nested":[1,true]},"editor.tabSize":4}',
  );
  store.set("session.editor.tabSize", 2);
  store.set("editor.indentSize", 6);
  store.set("session.editor.tabSize", undefined);
  expect(JSON.parse(file()!)).toEqual({
    future: { nested: [1, true] },
    "editor.tabSize": 4,
    "editor.indentSize": 6,
  });
  expect(
    resolveEditorSettings(store.snapshot().document, "session").tabSize,
  ).toBe(4);
});
it("inherits global fonts and removes a session override without writing defaults", () => {
  const { store, file } = fixture();
  store.set("editor.fontFamily", '"D2Coding", monospace');
  expect(
    resolveEditorSettings(store.snapshot().document, "session").fontFamily,
  ).toBe('"D2Coding", monospace');
  store.set("session.editor.fontFamily", "monospace");
  expect(resolveEditorSettings(store.snapshot().document).fontFamily).toBe(
    '"D2Coding", monospace',
  );
  expect(
    resolveEditorSettings(store.snapshot().document, "session").fontFamily,
  ).toBe("monospace");
  store.set("session.editor.fontFamily", undefined);
  expect(
    resolveEditorSettings(store.snapshot().document, "session").fontFamily,
  ).toBe('"D2Coding", monospace');
  expect(JSON.parse(file()!)).toEqual({
    "editor.fontFamily": '"D2Coding", monospace',
  });
});
it("inherits a complete Google selection and replaces its provider with a local session font", () => {
  const { store, file } = fixture();
  store.set("editor.fontFamily", { provider: "google", family: "Roboto Mono" });
  expect(
    resolveEditorSettings(store.snapshot().document, "session"),
  ).toMatchObject({
    fontFamily: '"Roboto Mono", monospace',
    googleFont: "Roboto Mono",
  });
  store.set("session.editor.fontFamily", "monospace");
  const session = resolveEditorSettings(store.snapshot().document, "session");
  expect(session.fontFamily).toBe("monospace");
  expect(session.googleFont).toBeUndefined();
  store.set("session.editor.fontFamily", undefined);
  expect(
    resolveEditorSettings(store.snapshot().document, "session").googleFont,
  ).toBe("Roboto Mono");
  expect(JSON.parse(file()!)).toEqual({
    "editor.fontFamily": { provider: "google", family: "Roboto Mono" },
  });
  for (const font of [
    null,
    {},
    { provider: "other", family: "Roboto Mono" },
    { provider: "google", family: "" },
    { provider: "google", family: 'Bad"; font' },
    { provider: "google", family: " Bad" },
  ]) {
    expect(() =>
      parseSettings(JSON.stringify({ "editor.fontFamily": font })),
    ).toThrow();
  }
});
it("does not write defaults on read, and notifications follow a successful whole-file save", () => {
  const { store, file } = fixture();
  expect(file()).toBeNull();
  let observed = "";
  const unsubscribe = store.subscribe(() => {
    observed = file()!;
  });
  const raw = '{ "editor.tabSize": 8 }';
  store.save(raw);
  expect(observed).toBe(raw);
  expect(store.snapshot().raw).toBe(raw);
  unsubscribe();
});
it("rejects malformed updates and quota failures without losing the previous file or applying unsaved values", () => {
  const { store, storage, file } = fixture('{"editor.tabSize":4}');
  const before = store.snapshot();
  expect(() => store.save('{"editor.tabSize":0}')).toThrow();
  expect(store.snapshot()).toBe(before);
  storage.setItem = () => {
    throw new Error("quota");
  };
  expect(() => store.set("editor.tabSize", 8)).toThrow("quota");
  expect(file()).toBe('{"editor.tabSize":4}');
  expect(store.snapshot()).toBe(before);
});
it("retains invalid file text for recovery instead of overwriting it from form controls", () => {
  const { store, file } = fixture('{"broken"');
  expect(store.snapshot().valid).toBe(false);
  expect(store.snapshot().raw).toBe('{"broken"');
  expect(() => store.set("editor.tabSize", 4)).toThrow();
  expect(file()).toBe('{"broken"');
  store.save("{}");
  expect(store.snapshot().valid).toBe(true);
});
it("detects stale file saves and merges form changes against the latest stored file", () => {
  const { store, storage, file } = fixture('{"editor.tabSize":4}');
  const before = store.snapshot().raw;
  storage.setItem("settings", '{"editor.tabSize":8,"future":true}');
  expect(() => store.save("{}", before)).toThrow("changed");
  expect(store.snapshot().document["editor.tabSize"]).toBe(8);
  store.set("session.editor.tabSize", 2);
  expect(JSON.parse(file()!)).toEqual({
    "editor.tabSize": 8,
    future: true,
    "session.editor.tabSize": 2,
  });
});
it("reflects external replacement/removal and ignores prototype-shaped unknown settings", () => {
  const { store } = fixture();
  store.sync('{"__proto__":{"editor.tabSize":16},"editor.tabSize":8}');
  expect(resolveEditorSettings(store.snapshot().document).tabSize).toBe(8);
  expect(Object.hasOwn(store.snapshot().document, "__proto__")).toBe(true);
  store.sync(null);
  expect(resolveEditorSettings(store.snapshot().document)).toEqual(
    defaultEditorSettings,
  );
});
it("survives unavailable browser storage and bounds oversized files", () => {
  const store = new SettingsStore({
    getItem: () => {
      throw new Error("denied");
    },
    setItem: () => {
      throw new Error("denied");
    },
  });
  expect(store.snapshot().valid).toBe(false);
  expect(resolveEditorSettings(store.snapshot().document)).toEqual(
    defaultEditorSettings,
  );
  expect(() => parseSettings(" ".repeat(1024 * 1024 + 1))).toThrow("1 MiB");
});

it("accepts persisted theme preferences and rejects unsupported values without overwriting the file", () => {
  for (const theme of ["light", "dark", "system"])
    expect(
      parseSettings(JSON.stringify({ "ui.theme": theme }))["ui.theme"],
    ).toBe(theme);
  const { store, file } = fixture('{"ui.theme":"dark"}');
  for (const theme of ["auto", "LIGHT", null, 1, true])
    expect(() => store.set("ui.theme", theme)).toThrow("Unsupported theme");
  expect(file()).toBe('{"ui.theme":"dark"}');
  store.set("ui.theme", undefined);
  expect(store.snapshot().document["ui.theme"]).toBeUndefined();
});

it("persists display preferences and rejects non-boolean values without losing settings", () => {
  const { store, file } = fixture('{"editor.tabSize":8}');
  for (const key of [
    "composer.showControlCharacters",
    "composer.wordWrap",
    "editor.wordWrap",
    "editor.showControlCharacters",
    "session.panel.projectCollapse",
  ]) {
    for (const value of [true, false]) {
      store.set(key, value);
      expect(parseSettings(file()!)[key]).toBe(value);
    }
    const saved = file();
    for (const invalid of [1, "false", null])
      expect(() => store.set(key, invalid)).toThrow();
    expect(file()).toBe(saved);
  }
  expect(parseSettings(file()!)["editor.tabSize"]).toBe(8);
});
