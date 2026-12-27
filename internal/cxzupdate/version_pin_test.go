package cxzupdate

import (
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/versionpin"
	"path/filepath"
	"testing"
)

func TestReleasePinOverridesAutomaticPolicy(t *testing.T) {
	root := t.TempDir()
	if e := versionpin.Save(root, versionpin.Pin{Version: "v0.1.0", Ready: true}); e != nil {
		t.Fatal(e)
	}
	if e := SetPolicy(root, true); e == nil {
		t.Fatal("enabled automatic update over pin")
	}
	// The release pin takes precedence over the saved update policy.
	if e := core.WriteJSON(filepath.Join(root, "cxz-update-policy.json"), versionpin.UpdatePolicy{Mode: versionpin.ModeSelf}); e != nil {
		t.Fatal(e)
	}
	p, e := Policy(root)
	if e != nil || p.Active() {
		t.Fatal("pin bypassed", e)
	}
	if e = versionpin.Clear(root); e != nil {
		t.Fatal(e)
	}
	p, e = Policy(root)
	if e != nil || !p.Active() {
		t.Fatal("unpin did not restore default policy", e)
	}
}

func TestChannelSelectionEnablesAutomaticPolicy(t *testing.T) {
	root := t.TempDir()
	if e := versionpin.Save(root, versionpin.Pin{Version: "v0.1.2", Channel: "stable", Ready: true}); e != nil {
		t.Fatal(e)
	}
	if p, e := Policy(root); e != nil || !p.Active() {
		t.Fatal("channel was treated as fixed pin", e)
	}
	if e := SetPolicy(root, false); e != nil {
		t.Fatal(e)
	}
	if c, e := versionpin.Channel(root); e != nil || c != "stable" {
		t.Fatal("pause discarded channel", c, e)
	}
}
