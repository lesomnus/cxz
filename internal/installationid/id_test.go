package installationid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestTheIDIsMadeOnce(t *testing.T) {
	root := t.TempDir()
	if _, err := Load(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var ids [2]string
	for i := range ids {
		if err := Ensure(root); err != nil {
			t.Fatal(err)
		}
		id, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	if ids[0] == "" || ids[0] != ids[1] {
		t.Fatal("another start made another ID:", ids)
	}
	other := t.TempDir()
	if err := Ensure(other); err != nil {
		t.Fatal(err)
	}
	// Both are of this host.
	if id, err := Load(other); err != nil || id == ids[0] {
		t.Fatal(id, err)
	}
}

func TestADamagedIDIsNotReplaced(t *testing.T) {
	for _, text := range []string{"", "not an id\n", "00000000-0000-0000-0000-000000000000"} {
		root := t.TempDir()
		path := filepath.Join(root, Filename)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Ensure(root); err == nil {
			t.Fatalf("%q was accepted", text)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != text {
			t.Fatalf("%q became %q: %v", text, b, err)
		}
		if id, err := Load(root); id != "" || err == nil {
			t.Fatal(id, err)
		}
	}
}
