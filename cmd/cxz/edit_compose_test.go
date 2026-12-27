package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/settings"
)

func TestComposeEditorDefaultCustomAndIncludes(t *testing.T) {
	root := t.TempDir()
	path, changed, err := editDockerCompose(root, func(draft string) error {
		b, err := os.ReadFile(draft)
		if err != nil || !strings.Contains(string(b), "# include:") {
			t.Fatal("template missing", err)
		}
		return nil
	})
	if err != nil || !changed || path != filepath.Join(root, projectconfig.Filename) {
		t.Fatal(path, changed, err)
	}
	if _, err := os.Stat(settings.Path(root)); !os.IsNotExist(err) {
		t.Fatal("default editor changed settings", err)
	}
	if spec, err := (projectconfig.Config{}).Snapshot(root); err != nil || len(spec.Compose) != 0 {
		t.Fatal("default template activates override", spec, err)
	}
	path, changed, err = editDockerCompose(root, func(string) error { return nil })
	if err != nil || changed {
		t.Fatal(path, changed, err)
	}
	if err := settings.Save(root, settings.Config{Devcontainer: projectconfig.Config{Compose: "custom/compose.yaml"}}); err != nil {
		t.Fatal(err)
	}
	path, changed, err = editDockerCompose(root, func(draft string) error {
		if err := os.WriteFile(filepath.Join(filepath.Dir(draft), "extra.yaml"), []byte("services:\n  dev:\n    environment:\n      SAMPLE: included\n"), 0600); err != nil {
			return err
		}
		return os.WriteFile(draft, []byte("include: [./extra.yaml]\n"), 0600)
	})
	if err != nil || !changed || path != filepath.Join(root, "custom", "compose.yaml") {
		t.Fatal(path, changed, err)
	}
}

func TestComposeEditorRetainsInvalidAndConflictingDrafts(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, projectconfig.Filename)
	if err := os.WriteFile(path, []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, changed, err := editDockerCompose(root, func(draft string) error { return os.WriteFile(draft, []byte("include: [./missing.yaml]\n"), 0600) })
	if err == nil || changed || !strings.Contains(err.Error(), "draft kept") {
		t.Fatal(changed, err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "services: {}\n" {
		t.Fatal("invalid draft overwrote original")
	}
	_, changed, err = editDockerCompose(root, func(draft string) error {
		if err := os.WriteFile(path, []byte("# concurrent edit\nservices: {}\n"), 0600); err != nil {
			return err
		}
		return os.WriteFile(draft, []byte("services: {}\n"), 0600)
	})
	if err == nil || changed || !strings.Contains(err.Error(), "changed while editing") {
		t.Fatal(changed, err)
	}
	got, _ = os.ReadFile(path)
	if !strings.Contains(string(got), "concurrent edit") {
		t.Fatal("concurrent edit lost")
	}
}

func TestComposeEditorRejectsAnEmbeddedOverride(t *testing.T) {
	root := t.TempDir()
	const cfg = `{"devcontainer":{"compose":{"services":{"dev":{"image":"alpine"}}}}}`
	if err := os.WriteFile(settings.Path(root), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, projectconfig.Filename)
	const original = "services: {}\n"
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
		}
		_, changed, err := editDockerCompose(root, func(string) error {
			t.Fatal("opened a draft for invalid settings")
			return nil
		})
		if err == nil || changed || !strings.Contains(err.Error(), "devcontainer.compose must be a file path") {
			t.Fatal(changed, err)
		}
		if b, err := os.ReadFile(settings.Path(root)); err != nil || string(b) != cfg {
			t.Fatal("rewrote settings", err)
		}
		b, err := os.ReadFile(path)
		if exists && (err != nil || string(b) != original) || !exists && !os.IsNotExist(err) {
			t.Fatal("changed the default file", err)
		}
	}
}

func TestComposeEditorRejectsSettingsChange(t *testing.T) {
	root := t.TempDir()
	_, changed, err := editDockerCompose(root, func(string) error {
		return settings.Save(root, settings.Config{Devcontainer: projectconfig.Config{Compose: "other.yaml"}})
	})
	if err == nil || changed || !strings.Contains(err.Error(), "settings changed") {
		t.Fatal(changed, err)
	}
	if _, err := os.Stat(filepath.Join(root, projectconfig.Filename)); !os.IsNotExist(err) {
		t.Fatal("saved to stale selection", err)
	}
}

func TestComposeEditorLeavesADanglingLinkAlone(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, projectconfig.Filename)
	if err := os.Symlink("elsewhere.yaml", file); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	if _, changed, err := editDockerCompose(root, func(string) error {
		t.Fatal("opened a draft through a dangling link")
		return nil
	}); err == nil || changed {
		t.Fatal("unexpected save", err)
	}
	if dst, err := os.Readlink(file); err != nil || dst != "elsewhere.yaml" {
		t.Fatal("replaced the symbolic link", dst, err)
	}
}

func TestComposeEditorChecksTheSelectedLinkAgainBeforeSaving(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, projectconfig.Filename)
	const before = "services: {}\n"
	for _, file := range []string{"one.yaml", "two.yaml"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(before), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("one.yaml", link); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	_, changed, err := editDockerCompose(root, func(draft string) error {
		if err := os.Remove(link); err != nil {
			return err
		}
		if err := os.Symlink("two.yaml", link); err != nil {
			return err
		}
		return os.WriteFile(draft, []byte("# edit\n"+before), 0600)
	})
	if err == nil || changed || !strings.Contains(err.Error(), "path changed") {
		t.Fatal(changed, err)
	}
	for _, file := range []string{"one.yaml", "two.yaml"} {
		if got, err := os.ReadFile(filepath.Join(root, file)); err != nil || string(got) != before {
			t.Fatal("overwrote a file after the target changed", file, err)
		}
	}
}

func TestComposeEditorReportsTheSelectedPath(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, projectconfig.Filename)
	file := filepath.Join(root, "actual.yaml")
	if err := os.WriteFile(file, []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("actual.yaml", link); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	const edited = "# edited\nservices: {}\n"
	got, changed, err := editDockerCompose(root, func(draft string) error { return os.WriteFile(draft, []byte(edited), 0600) })
	if err != nil || !changed || got != link {
		t.Fatal(got, changed, err)
	}
	if target, err := os.Readlink(link); err != nil || target != "actual.yaml" {
		t.Fatal(target, err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != edited {
		t.Fatal("link target not updated", err)
	}
}
