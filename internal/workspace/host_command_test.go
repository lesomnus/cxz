package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrustIsForTheScriptThatACommandRuns(t *testing.T) {
	for name, command := range map[string]string{
		"path":          `"./.devcontainer/init.sh"`,
		"interpreter":   `["bash","-e",".devcontainer/init.sh"]`,
		"in a shell":    `"cd .devcontainer && FOO=1 ./init.sh >/dev/null"`,
		"by name":       `{"one":"true","two":["sh","-c","exec '.devcontainer/init.sh' x"]}`,
		"with variable": `"${localWorkspaceFolder}/.devcontainer/init.sh"`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"a","initializeCommand":` + command + `}`, "init.sh": "echo one"})
			expectAsked(t, f.asked(t), `runs or reads a file of the workspace on the host: ".devcontainer/init.sh"`)
			if err := f.render(t).trust.put(f.p, true); err != nil {
				t.Fatal(err)
			}
			if got := f.asked(t); got != "" {
				t.Fatal("asked again", got)
			}
			f.write(t, "init.sh", "echo two")
			if got := f.asked(t); got == "" {
				t.Fatal("the script changed and nobody was asked")
			}
			if err := os.Remove(filepath.Join(f.p.Workspace, ".devcontainer", "init.sh")); err != nil {
				t.Fatal(err)
			}
			f.link(t, "/etc/hostname", ".devcontainer/init.sh")
			expectAsked(t, f.asked(t), `outside the workspace on the host: "/etc/hostname"`)
		})
	}
}

// The files are read again by whoever uses them. What was said yes to has to be
// what is there right before that.
func TestWhatChangedSinceItWasDecidedIsNotUsed(t *testing.T) {
	for name, change := range map[string]func(*testing.T, accessProject){
		"nothing": func(*testing.T, accessProject) {},
		"configuration": func(t *testing.T, f accessProject) {
			f.write(t, "devcontainer.json", `{"service":"dev","dockerComposeFile":"c.yaml","privileged":true}`)
		},
		"comment": func(t *testing.T, f accessProject) {
			f.write(t, "devcontainer.json", `{"service":"dev", "dockerComposeFile":"c.yaml"}`)
		},
		"Compose file": func(t *testing.T, f accessProject) {
			f.write(t, "c.yaml", "include: [more.yaml]\nservices: {dev: {image: b}}")
		},
		"included file": func(t *testing.T, f accessProject) {
			f.write(t, "more.yaml", "services: {x: {image: a, volumes: ['/:/h']}}")
		},
		"gone": func(t *testing.T, f accessProject) {
			os.Remove(filepath.Join(f.p.Workspace, ".devcontainer", "c.yaml"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccessProject(t, map[string]string{"devcontainer.json": `{"service":"dev","dockerComposeFile":"c.yaml"}`, "c.yaml": "include: [more.yaml]\nservices: {dev: {image: a}}", "more.yaml": "services: {}"})
			if err := os.MkdirAll(filepath.Join(f.m.Root, "projects"), 0700); err != nil {
				t.Fatal(err)
			}
			was := f.render(t)
			change(t, f)
			if err := f.m.unchanged(t.Context(), f.p, was); (err == nil) != (name == "nothing") {
				t.Fatal(err)
			}
		})
	}
}
