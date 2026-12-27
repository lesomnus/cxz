package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/projectid"
)

func TestRejectDetachedProjectVolume(t *testing.T) {
	var p Project
	if err := json.Unmarshal([]byte(`{"ID":"abc","Volume":"private"}`), &p); err == nil {
		t.Fatal("accepted an incompatible state layout")
	}
}

// The subpath a project container mounts and the directory the manager writes
// are the same place, said two ways.
func TestProjectStateIsOnePlace(t *testing.T) {
	m := specManager(t)
	dir, subpath := m.projectState("abc")
	if !strings.HasSuffix(dir, "/projects/abc/state") {
		t.Fatal(dir)
	}
	if subpath != "projects/abc/state" {
		t.Fatal(subpath)
	}
	if !strings.HasPrefix(dir, m.Root) {
		t.Fatal("the directory is not under the manager's root:", dir)
	}
}

func TestHelperMountsOnlyTheProjectDirectory(t *testing.T) {
	m := specManager(t)
	p := &Project{ID: projectid.New()}
	mount := m.stateMount(p, "/cxz/state", true)
	if mount.volume != m.StateVolume {
		t.Fatal("the mount source is", mount.volume)
	}
	if mount.subpath != "projects/"+p.ID+"/state" {
		t.Fatal("the subpath is", mount.subpath)
	}
	if !mount.write {
		t.Fatal("write was dropped")
	}
	if loc := m.stateLocation(p); !strings.Contains(loc, m.StateVolume) || strings.HasSuffix(loc, ":") {
		t.Fatal("the location says nothing useful:", loc)
	}
}

func TestRuntimeJSONRoundTripsWithoutAContainer(t *testing.T) {
	ctx := context.Background()
	m := specManager(t)
	p := &Project{ID: projectid.New()}
	dir, _ := m.projectState(p.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}

	// Nothing written yet is not an error, it is nothing.
	b, err := m.readRuntime(ctx, p)
	if err != nil || len(b) != 0 {
		t.Fatal("an absent runtime.json was not empty", err, string(b))
	}
	if err = m.writeRuntime(ctx, p, Runtime{Token: "t0ken"}); err != nil {
		t.Fatal(err)
	}
	b, err = m.readRuntime(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "t0ken") {
		t.Fatal("read back", string(b))
	}
	if _, err = os.Stat(filepath.Join(dir, "runtime.next")); !os.IsNotExist(err) {
		t.Fatal("the temporary file was left behind")
	}
}
