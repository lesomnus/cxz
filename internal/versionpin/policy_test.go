package versionpin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyANewInstallationDefaultsToSelf(t *testing.T) {
	root := t.TempDir()
	if p, err := ReadUpdatePolicy(root); err != nil || !p.Active() || p.Hub != "" {
		t.Fatal(p, err)
	}
	for _, malformed := range []string{
		`{}`, `{"enabled":true}`, `{"mode":"wrong"}`, `{"mode":"manual","hub":"https://example.org"}`,
		`{"mode":"hub"}`, `{"mode":"hub","hub":"http://example.org"}`,
	} {
		if err := os.WriteFile(filepath.Join(root, updatePolicyFile), []byte(malformed), 0600); err != nil {
			t.Fatal(err)
		}
		if p, err := ReadUpdatePolicy(root); err == nil || p.Active() {
			t.Fatal(malformed, p, err)
		}
	}
}

func TestAnUpdatePolicyFollowsTheSameHubAcrossVersionChanges(t *testing.T) {
	root := t.TempDir()
	want := UpdatePolicy{Mode: ModeHub, Hub: "https://updates.example"}
	if err := WriteUpdatePolicy(root, want); err != nil {
		t.Fatal(err)
	}
	check := func(policy UpdatePolicy) {
		t.Helper()
		if got, err := ReadUpdatePolicy(root); err != nil || got != policy {
			t.Fatal(got, policy, err)
		}
	}
	pin := Pin{Version: "v0.2.0", Channel: "stable", Generation: "one"}
	if err := Save(root, pin); err != nil {
		t.Fatal(err)
	}
	check(UpdatePolicy{Mode: ModeManual})
	pin.Ready = true
	if err := Save(root, pin); err != nil {
		t.Fatal(err)
	}
	check(want)
	if err := Save(root, Pin{Version: "v0.2.0", Generation: "two", Ready: true}); err != nil {
		t.Fatal(err)
	}
	check(UpdatePolicy{Mode: ModeManual})
	if err := Clear(root); err != nil {
		t.Fatal(err)
	}
	check(want)
}
