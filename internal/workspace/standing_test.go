package workspace

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectconfig"
)

func TestAProjectSaysWhetherItsContainerIsOfTheConfigurationNow(t *testing.T) {
	stands := func(f accessProject) (template, outdated *bool) {
		t.Helper()
		before, err := os.ReadDir(filepath.Join(f.m.Root, "projects"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		out := &api.RenderDevcontainerReply{}
		f.m.standing(t.Context(), f.p, out)
		after, _ := os.ReadDir(filepath.Join(f.m.Root, "projects"))
		if len(after) != len(before) {
			t.Fatal("something was left behind", before, after)
		}
		return out.DefaultTemplate, out.Outdated
	}
	is := func(v *bool, want bool) bool { return v != nil && *v == want }

	f := newAccessProject(t, nil)
	f.render(t) // Makes the project's directory.
	if template, outdated := stands(f); !is(template, true) || outdated != nil {
		t.Fatal("there is no container", template, outdated)
	}
	made := func(f accessProject) {
		if err := os.MkdirAll(f.m.projectDir(f.p), 0700); err != nil {
			t.Fatal(err)
		}
		f.p.ContainerID, f.p.ConfigDigest = "c", f.render(t).trust.Digest()
	}
	made(f)
	if template, outdated := stands(f); !is(template, true) || !is(outdated, false) {
		t.Fatal(template, outdated)
	}
	// Both of what the installation gives make it another container.
	if err := projectconfig.Save(f.m.Root, projectconfig.Spec{Compose: json.RawMessage(`{"services":{"${DEVCONTAINER_SERVICE}":{"environment":{"A":"b"}}}}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("docker"); err == nil { // It merges them.
		if _, outdated := stands(f); !is(outdated, true) {
			t.Fatal("the shared override", outdated)
		}
		made(f)
	}
	if err := projectconfig.Save(f.m.Root, projectconfig.Spec{Template: &projectconfig.DefaultTemplate{Files: map[string]projectconfig.TemplateFile{"devcontainer.json": {Data: []byte(`{"image":"alpine"}`)}}}}); err != nil {
		t.Fatal(err)
	}
	if template, outdated := stands(f); !is(template, true) || !is(outdated, true) {
		t.Fatal("the template", template, outdated)
	}

	f = newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"alpine"}`})
	made(f)
	if template, outdated := stands(f); !is(template, false) || !is(outdated, false) {
		t.Fatal(template, outdated)
	}
	f.write(t, "devcontainer.json", `{"image":"alpine:3"}`)
	if _, outdated := stands(f); !is(outdated, true) {
		t.Fatal(outdated)
	}
	f.write(t, "devcontainer.json", `{`)
	if template, outdated := stands(f); !is(template, false) || outdated != nil {
		t.Fatal("it cannot be read", template, outdated)
	}
}
