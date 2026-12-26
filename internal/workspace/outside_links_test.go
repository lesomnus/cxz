package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/configtrust"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Every file that the Manager, or what it runs, opens because a project has it
// or names it. Each is in turn a link that leads out of the workspace, to a file
// that the Manager can read and to one that it does not see. A file to add here
// is one that something new reads.
func TestNoProjectFileLeadsOutsideUnnoticed(t *testing.T) {
	const image, compose = `{"image":"alpine"}`, `{"dockerComposeFile":"compose.yaml","service":"dev"}`
	const feature = `{"image":"alpine","features":{"./own":{}}}`
	service := func(keys string) map[string]string {
		return map[string]string{"devcontainer.json": compose, "compose.yaml": "services: {dev: {image: alpine, " + keys + "}}\n"}
	}
	built := func(keys string) map[string]string {
		return map[string]string{"devcontainer.json": compose, "compose.yaml": "services: {dev: {build: " + keys + "}}\n"}
	}
	single := func(config string) map[string]string { return map[string]string{"devcontainer.json": config} }
	for _, tc := range []struct {
		name  string
		files map[string]string
		// link is the file in the workspace, and content what it leads to.
		link, content string
		// refused is that no answer lets it through; else it is asked about.
		refused bool
		// quiet is that a link to nothing the Manager sees is nothing to it.
		quiet bool
	}{
		{"the configuration", nil, ".devcontainer/devcontainer.json", image, true, false},
		{"its directory", nil, ".devcontainer", "", true, false},
		{"the configuration at the top", nil, ".devcontainer.json", image, true, false},
		{"one of several configurations", nil, ".devcontainer/one", "", true, false},
		{"the lock file", single(feature), ".devcontainer/devcontainer-lock.json", "{}", true, false},
		{"a local feature", single(feature), ".devcontainer/own", "", false, false},
		{"a local feature's directory", single(`{"image":"alpine","features":{"./all/own":{}}}`), ".devcontainer/all", "", false, false},
		{"a local feature's description", single(feature), ".devcontainer/own/devcontainer-feature.json", `{"id":"own"}`, false, false},
		{"what a feature depends on", map[string]string{"devcontainer.json": feature, "own/devcontainer-feature.json": `{"id":"own","dependsOn":{"./other":{}}}`}, ".devcontainer/other", "", false, false},
		{"the Dockerfile", single(`{"build":{"dockerfile":"Dockerfile"}}`), ".devcontainer/Dockerfile", "FROM alpine", false, false},
		{"the Dockerfile, as it was called", single(`{"dockerFile":"Dockerfile"}`), ".devcontainer/Dockerfile", "FROM alpine", false, false},
		{"the build context", single(`{"build":{"dockerfile":"Dockerfile","context":"ctx"}}`), ".devcontainer/ctx", "", false, false},
		{"the ignore file", single(`{"build":{"dockerfile":"Dockerfile"}}`), ".devcontainer/.dockerignore", "x", false, false},
		{"the ignore file of a Dockerfile", single(`{"build":{"dockerfile":"Dockerfile"}}`), ".devcontainer/Dockerfile.dockerignore", "x", false, false},
		{"a build context by option", single(`{"build":{"dockerfile":"Dockerfile","options":["--build-context=a=${localWorkspaceFolder}/ctx"]}}`), "ctx", "", false, false},
		{"a build cache", single(`{"build":{"dockerfile":"Dockerfile","cacheFrom":"type=local,src=${localWorkspaceFolder}/cache"}}`), "cache", "", false, false},
		{"a mount", single(`{"image":"alpine","mounts":["type=bind,source=${localWorkspaceFolder}/data,target=/x"]}`), "data", "", false, false},
		{"the workspace's mount", single(`{"image":"alpine","workspaceMount":"type=bind,source=${localWorkspaceFolder}/data,target=/x","workspaceFolder":"/x"}`), "data", "", false, false},
		{"--env-file", single(`{"image":"alpine","runArgs":["--env-file","${localWorkspaceFolder}/values"]}`), "values", "A=b", false, false},
		{"--label-file", single(`{"image":"alpine","runArgs":["--label-file","${localWorkspaceFolder}/values"]}`), "values", "A=b", false, false},
		{"what initializeCommand names", single(`{"image":"alpine","initializeCommand":"sh init.sh"}`), "init.sh", "true", false, false},

		{"a Compose file", single(compose), ".devcontainer/compose.yaml", "services: {dev: {image: alpine}}", false, false},
		{"a second Compose file", map[string]string{"devcontainer.json": `{"dockerComposeFile":["compose.yaml","more.yaml"],"service":"dev"}`, "compose.yaml": "services: {dev: {image: alpine}}\n"},
			".devcontainer/more.yaml", "services: {more: {image: alpine}}", false, false},
		{"include", map[string]string{"devcontainer.json": compose, "compose.yaml": "include: [more.yaml]\nservices: {dev: {image: alpine}}\n"}, ".devcontainer/more.yaml", "services: {more: {image: alpine}}", false, false},
		{"the variables of an include", map[string]string{"devcontainer.json": compose, "compose.yaml": "include: [{path: more.yaml, env_file: values}]\nservices: {dev: {image: alpine}}\n", "more.yaml": "services: {more: {image: alpine}}\n"},
			".devcontainer/values", "A=b", false, false},
		{"the directory of an include", map[string]string{"devcontainer.json": compose, "compose.yaml": "include: [{path: more.yaml, project_directory: sub}]\nservices: {dev: {image: alpine}}\n", "more.yaml": "services: {more: {image: alpine, env_file: values}}\n"},
			".devcontainer/sub", "", false, true},
		{"extends", service("extends: {file: more.yaml, service: more}"), ".devcontainer/more.yaml", "services: {more: {image: alpine}}", false, false},
		{".env", service("environment: ['A=${A}']"), ".devcontainer/.env", "A=b", false, true},
		{"env_file", service("env_file: values"), ".devcontainer/values", "A=b", false, false},
		{"env_file in full", service("env_file: [{path: values, required: false}]"), ".devcontainer/values", "A=b", false, false},
		{"label_file", service("label_file: values"), ".devcontainer/values", "A=b", false, false},
		{"a volume", service("volumes: ['./data:/x']"), ".devcontainer/data", "", false, false},
		{"a secret", map[string]string{"devcontainer.json": compose, "compose.yaml": "services: {dev: {image: alpine, secrets: [s]}}\nsecrets: {s: {file: values}}\n"}, ".devcontainer/values", "x", false, false},
		{"a config", map[string]string{"devcontainer.json": compose, "compose.yaml": "services: {dev: {image: alpine, configs: [s]}}\nconfigs: {s: {file: values}}\n"}, ".devcontainer/values", "x", false, false},
		{"a volume by its driver", map[string]string{"devcontainer.json": compose, "compose.yaml": "services: {dev: {image: alpine, volumes: ['v:/x']}}\nvolumes: {v: {driver_opts: {type: none, o: bind, device: \"${PWD:-}/data\"}}}\n"}, "data", "", false, false},
		{"Compose's build context", built("ctx"), ".devcontainer/ctx", "", false, false},
		{"Compose's Dockerfile", built("{context: ., dockerfile: Other}"), ".devcontainer/Other", "FROM alpine", false, false},
		{"Compose's Dockerfile, not named", built("."), ".devcontainer/Dockerfile", "FROM alpine", false, false},
		{"Compose's Dockerfile, not named in full", built("{context: .}"), ".devcontainer/Dockerfile", "FROM alpine", false, false},
		{"Compose's ignore file", built("."), ".devcontainer/.dockerignore", "x", false, false},
		{"Compose's ignore file of a Dockerfile", built("{context: ., dockerfile: Other}"), ".devcontainer/Other.dockerignore", "x", false, false},
		{"another context of Compose's build", built("{context: ., additional_contexts: {a: ctx}}"), ".devcontainer/ctx", "", false, false},
		{"a cache of Compose's build", built("{context: ., cache_from: ['type=local,src=${PWD:-}/cache']}"), "cache", "", false, false},
		{"an SSH key of Compose's build", built("{context: ., ssh: ['key=${PWD:-}/key']}"), "key", "x", false, false},
	} {
		for _, seen := range []bool{true, false} {
			name := tc.name + ", which the Manager sees"
			if !seen {
				name = tc.name + ", which it does not"
			}
			t.Run(name, func(t *testing.T) {
				f := newAccessProject(t, nil)
				t.Setenv("PWD", f.p.Workspace)
				target := filepath.Join(t.TempDir(), "target")
				if seen {
					if tc.content != "" {
						if err := os.WriteFile(target, []byte(tc.content), 0600); err != nil {
							t.Fatal(err)
						}
					} else {
						// Whatever it is taken for, that is in it.
						inside := map[string]string{"devcontainer-feature.json": `{"id":"own"}`, "own/devcontainer-feature.json": `{"id":"own"}`, "values": "A=b", "Dockerfile": "FROM alpine"}
						if tc.refused {
							inside["devcontainer.json"] = image
						}
						for file, text := range inside {
							file = filepath.Join(target, file)
							if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
								t.Fatal(err)
							}
							if err := os.WriteFile(file, []byte(text), 0600); err != nil {
								t.Fatal(err)
							}
						}
					}
				}
				if tc.link == ".devcontainer" {
					if err := os.Remove(filepath.Join(f.p.Workspace, tc.link)); err != nil {
						t.Fatal(err)
					}
				}
				for name, text := range tc.files {
					f.write(t, name, text)
				}
				if err := os.MkdirAll(filepath.Dir(filepath.Join(f.p.Workspace, tc.link)), 0700); err != nil {
					t.Fatal(err)
				}
				f.link(t, target, tc.link)

				added := addable(f.p)
				got, err := f.m.render(t.Context(), f.p, t.TempDir())
				if err == nil {
					err = got.trust.put(f.p, false)
				}
				if tc.quiet && !seen {
					if err != nil {
						t.Error(err)
					}
					return
				}
				if err == nil {
					t.Fatal("nothing was said")
				}
				if strings.Contains(err.Error(), "no such file") {
					t.Error(err)
				}
				if !configtrust.IsRequired(err) {
					// The one that Compose is given by name is asked about when it
					// is there to be judged, and no other is refused unsaid.
					if !tc.refused && seen || status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "outside the project's workspace") {
						t.Error(err)
					}
					if !isOutside(added) {
						t.Error("it is refused at the start, and was added:", added)
					}
					return
				}
				if tc.refused {
					t.Error("asked about, and not refused:", err)
				}
				if !strings.Contains(err.Error(), "outside the workspace") && !strings.Contains(err.Error(), "cannot tell") {
					t.Error(err)
				}
				if seen && !strings.Contains(err.Error(), "outside the workspace") {
					t.Error("it does not say that it is outside:", err)
				}
				if added != nil {
					t.Error("it is only asked about, and was not added:", added)
				}
			})
		}
	}
}

// Said in a dialog, so it says what is missing and not which call failed.
func TestAMissingConfigurationIsNamed(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".devcontainer"), 0700); err != nil {
		t.Fatal(err)
	}
	refused := func(config, want string) {
		t.Helper()
		err := addable(&Project{Workspace: root, Config: config})
		if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "openat") {
			t.Fatal(err)
		}
	}
	config := filepath.Join(root, ".devcontainer", "devcontainer.json")
	refused(config, `devcontainer.json" does not exist`)
	if err := os.WriteFile(config, []byte(`{"service":"dev","dockerComposeFile":"compose.yaml"}`), 0600); err != nil {
		t.Fatal(err)
	}
	refused(config, `compose.yaml" does not exist`)
}
