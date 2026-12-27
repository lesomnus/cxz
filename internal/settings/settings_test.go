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
	if err != nil || c.Agent != "" {
		t.Fatal(c, err)
	}
	c = Config{Agent: "codex", CodexModel: "test-model"}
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
	for _, raw := range []string{`{"agent":"other"}`, `{"token":"secret"}`, `{} {}`} {
		if err = os.WriteFile(filepath.Join(root, "settings.jsonc"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = Load(root); err == nil {
			t.Fatal("accepted", raw)
		}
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
	cfg.Agent = "claude"
	if err := Save(root, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(root)
	if err != nil || cfg.Agent != "claude" || cfg.ClaudeModel != "" {
		t.Fatal(cfg, err)
	}
	for _, name := range others {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != other {
			t.Fatal("changed another file", name, err)
		}
	}
}
