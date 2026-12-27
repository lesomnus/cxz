package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/settings"
)

func editDockerCompose(root string, open func(string) error) (string, bool, error) {
	settingsBefore, err := os.ReadFile(settings.Path(root))
	if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	settingsExisted := err == nil
	var cfg settings.Config
	if settingsExisted {
		cfg, err = settings.Parse(settingsBefore)
		if err != nil {
			return "", false, err
		}
	}
	selectedPath, err := cfg.Devcontainer.Path(root)
	if err != nil {
		return "", false, err
	}
	if err = os.MkdirAll(filepath.Dir(selectedPath), 0700); err != nil {
		return selectedPath, false, err
	}
	path, err := composeEditTarget(selectedPath)
	if err != nil {
		return selectedPath, false, err
	}
	original, err := projectconfig.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return path, false, err
	}
	existed := err == nil
	initial := original
	if !existed {
		initial = projectconfig.Template()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cxz-compose-edit-*.yaml")
	if err != nil {
		return path, false, err
	}
	draft := f.Name()
	keep := false
	defer func() {
		if !keep {
			os.Remove(draft)
		}
	}()
	if _, err = f.Write(initial); err != nil {
		f.Close()
		return path, false, err
	}
	if err = f.Close(); err != nil {
		return path, false, err
	}
	fail := func(err error) (string, bool, error) {
		keep = true
		return path, false, fmt.Errorf("Compose file unchanged; draft kept at %s: %w", draft, err)
	}
	if err = open(draft); err != nil {
		return fail(err)
	}
	edited, err := projectconfig.ReadFile(draft)
	if err != nil {
		return fail(err)
	}
	if _, err = projectconfig.SnapshotFile(selectedPath, edited); err != nil {
		return fail(err)
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return fail(err)
	}
	lock, err := core.Lock(filepath.Join(root, "settings.lock"))
	if err != nil {
		return fail(err)
	}
	defer lock.Close()
	fileLock, err := core.Lock(path + ".cxz.lock")
	if err != nil {
		return fail(err)
	}
	defer fileLock.Close()
	currentSettings, err := os.ReadFile(settings.Path(root))
	if err != nil && !os.IsNotExist(err) {
		return fail(err)
	}
	if (err == nil) != settingsExisted || !bytes.Equal(currentSettings, settingsBefore) {
		return fail(fmt.Errorf("settings changed while editing; reopen cxz edit docker-compose"))
	}
	if target, err := composeEditTarget(selectedPath); err != nil || target != path {
		return fail(fmt.Errorf("Compose path changed while editing; reopen cxz edit docker-compose"))
	}
	current, err := projectconfig.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fail(err)
	}
	if (err == nil) != existed || !bytes.Equal(current, original) {
		return fail(fmt.Errorf("Compose file changed while editing; reopen cxz edit docker-compose"))
	}
	changed := !existed || !bytes.Equal(edited, original)
	if changed {
		if err = core.WriteFile(path, edited); err != nil {
			return fail(err)
		}
	}
	// Report the path the user selected. Resolving junctions and Windows
	// path casing is only needed to lock and update the underlying file.
	return selectedPath, changed, nil
}

// Follow a selected link while leaving it in place. A dangling link also
// belongs to the user, so only a genuinely absent file can be created.
func composeEditTarget(path string) (string, error) {
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return filepath.EvalSymlinks(path)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(path)), nil
}
