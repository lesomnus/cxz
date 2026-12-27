package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestSettings(t *testing.T) {
	root := t.TempDir()
	c, err := Load(root)
	if err != nil || c.CodexModel != "" {
		t.Fatal(c, err)
	}
	c = Config{CodexModel: "test-model"}
	if err = Save(root, c); err != nil {
		t.Fatal(err)
	}
	c.Schema = SchemaReference
	got, err := Load(root)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal(got, err)
	}
	st, err := os.Stat(filepath.Join(root, "settings.jsonc"))
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatal("unsafe settings mode", err)
	}
	for _, value := range []string{"bad\nmodel", "--injected", "model name"} {
		if ValidateModel(value) == nil {
			t.Fatal("accepted", value)
		}
	}
	for _, raw := range []string{`{"agent":"codex"}`, `{"token":"secret"}`, `{} {}`} {
		if err = os.WriteFile(filepath.Join(root, "settings.jsonc"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = Load(root); err == nil {
			t.Fatal("accepted", raw)
		}
	}
}

func TestFileMappingsCanStillSelectAnAgent(t *testing.T) {
	c, err := Parse([]byte(`{"files":[{"src":"AGENTS.md","dst":"${AGENT_CONFIG_DIR}/AGENTS.md","agent":"codex"}]}`))
	if err != nil || len(c.Files) != 1 || c.Files[0].Agent != "codex" {
		t.Fatal(c, err)
	}
}

func TestOnlySettingsJSONCIsUsed(t *testing.T) {
	root := t.TempDir()
	const other = `{"claude_model":"unrelated"}`
	others := []string{"settings.json", "settings.jsonm"}
	for _, name := range others {
		if err := os.WriteFile(filepath.Join(root, name), []byte(other), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(root)
	if err != nil || cfg.ClaudeModel != "" {
		t.Fatal(cfg, err)
	}
	cfg.CodexModel = "test-model"
	if err := Save(root, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(root)
	if err != nil || cfg.CodexModel != "test-model" || cfg.ClaudeModel != "" {
		t.Fatal(cfg, err)
	}
	for _, name := range others {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != other {
			t.Fatal("changed another file", name, err)
		}
	}
}
