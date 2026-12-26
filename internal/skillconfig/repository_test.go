package skillconfig

import (
	"encoding/json"
	"testing"
)

func TestRepositoryInstructions(t *testing.T) {
	root := t.TempDir()
	on, off := true, false
	is := func(what, project string, want bool) {
		t.Helper()
		c, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		plan, _ := json.Marshal(c.Plan(project))
		runtime := t.TempDir()
		if err := SavePlan(runtime, plan); err != nil {
			t.Fatal(err)
		}
		if got, err := RepositoryOn(runtime); err != nil || got != want {
			t.Fatal(what, got, err)
		}
	}
	is("nobody decided", "p", true)
	if got, err := RepositoryOn(t.TempDir()); err != nil || !got {
		t.Fatal("a manager that says nothing means the default", got, err)
	}
	set := func(project string, v *bool) {
		t.Helper()
		if _, err := SetRepository(root, project, v); err != nil {
			t.Fatal(err)
		}
	}
	set("p", &off)
	is("the project said no", "p", false)
	is("another project", "q", true)
	set("", &off)
	set("p", &on)
	is("the project said yes", "p", true)
	is("the default", "q", false)
	if err := MigrateProject(root, "p", "r"); err != nil {
		t.Fatal(err)
	}
	is("under its new id", "r", true)
	is("under its old id", "p", false)
	if err := ForgetProject(root, "r"); err != nil {
		t.Fatal(err)
	}
	is("a project that is gone", "r", false)
	set("q", &on)
	set("q", nil)
	is("a project that follows the default again", "q", false)
}

func TestWhoBroughtASkill(t *testing.T) {
	root := t.TempDir()
	files := []File{{Path: "SKILL.md", Data: []byte("---\nname: review\ndescription: d\n---\n")}}
	if _, _, err := Put(root, "review", files); err != nil {
		t.Fatal(err)
	}
	if s, err := SetHub(root, "review", true); err != nil || !s.Hub {
		t.Fatal(s, err)
	}
	if s, err := SetEnabled(root, "review", true); err != nil || !s.Hub {
		t.Fatal("switching it made it the installation's own", s, err)
	}
	if s, _, err := Put(root, "review", files); err != nil || s.Hub {
		t.Fatal("what was stored here is said to be a hub's", s, err)
	}
}
