package workspace

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (f accessProject) outside(t *testing.T, name, text string) string {
	t.Helper()
	file := filepath.Join(f.m.Root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

// The real Compose, which resolves files and starts nothing.
func TestResolvedComposeReadsAsComposeDoes(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("docker compose is not installed")
	}
	f := newAccessProject(t, map[string]string{
		"compose.yaml": `include:
  - more/more.yaml
services:
  dev:
    image: ${IMAGE}
    volumes: [..:/w]
    env_file: [../project.env, {path: ./missing.env, required: false}, "WS/.devcontainer/absolute.env", "WS/.devcontainer/absolute.env.more"]
    extends: {file: base.yaml, service: base}
`,
		".env":              "IMAGE=from-dot-env\n",
		"base.yaml":         "services:\n  base:\n    command: from-base\n    label_file: labels\n",
		"labels":            "from=labels\n",
		"absolute.env":      "ABSOLUTE=one\n",
		"absolute.env.more": "MORE=two\n",
		"more/more.yaml":    "services:\n  other:\n    image: ${OTHER}\n    env_file: more.env\n",
		"more/more.env":     "INCLUDED=three\n",
		"more/.env":         "OTHER=from-the-other-dot-env\n",
	})
	f.write(t, "../project.env", "OWN=four\n")
	at := filepath.Join(f.p.Workspace, ".devcontainer", "compose.yaml")
	b, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, "compose.yaml", strings.ReplaceAll(string(b), "WS", f.p.Workspace))
	got, err := f.m.resolvedCompose(t.Context(), f.p, []string{at})
	if err != nil {
		t.Fatal(err)
	}
	want, err := exec.Command("docker", "compose", "--project-name", "cxz-"+testOwner[:12]+"-project", "-f", at, "config").Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	for _, v := range []string{"from-dot-env", "from-base", "from: labels", "ABSOLUTE: one", "MORE: two", "INCLUDED: three", "from-the-other-dot-env", "OWN: four"} {
		if !strings.Contains(string(got), v) {
			t.Errorf("%q is missing:\n%s", v, got)
		}
	}
}

func TestResolvedComposeRefusesWhatItCannotFollow(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // Nothing is run.
	for name, text := range map[string]string{
		"variable":        "services: {dev: {env_file: '${WHERE}'}}",
		"remote":          "include: [oci://registry.invalid/x]",
		"git":             "include: ['https://github.com/a/b.git']",
		"unknown shape":   "services: {dev: {env_file: [[a]]}}",
		"anchor":          "x-a: &a {env_file: OUT}\nservices: {dev: {<<: *a}}",
		"second document": "services: {}\n---\nservices: {dev: {env_file: OUT}}",
		"directory":       "include: [{path: ok.yaml, project_directory: ../..}]",
		"too high":        "services: {dev: {env_file: ../../x}}",
		"include values":  "include: [{path: ok.yaml, env_file: OUT}]",
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccessProject(t, map[string]string{"ok.yaml": "services: {}"})
			out := f.outside(t, "secret", "KEY=secret-value\n")
			f.write(t, "compose.yaml", strings.ReplaceAll(text, "OUT", out))
			_, err := f.m.resolvedCompose(t.Context(), f.p, []string{filepath.Join(f.p.Workspace, ".devcontainer", "compose.yaml")})
			if err == nil || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "executable file") {
				t.Fatal(err)
			}
		})
	}
}

func TestAProjectFileIsAFile(t *testing.T) {
	f := newAccessProject(t, nil)
	pipe := filepath.Join(f.p.Workspace, "pipe")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{pipe, f.p.Workspace} {
		if _, err := readProjectFile(f.p.Workspace, name); err == nil {
			t.Error("read", name)
		}
	}
}

// An error from a parser says what it met.
func TestStartDoesNotQuoteAFileOutside(t *testing.T) {
	f := newAccessProject(t, nil)
	key := f.outside(t, "ca.key", "-----BEGIN KEY-----\nsecret-value\n")
	for _, name := range []string{key, key + ".missing"} {
		f.write(t, "devcontainer.json", `{"service":"dev","dockerComposeFile":"`+name+`"}`)
		_, err := f.m.render(t.Context(), f.p, t.TempDir())
		if status.Code(err) != codes.InvalidArgument || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "BEGIN") || strings.Contains(err.Error(), "no such file") {
			t.Error(err)
		}
	}
	// With an override Compose is asked before anyone is, and says it too.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho 'unexpected character near \"secret-value\"' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	f.write(t, "devcontainer.json", `{"service":"dev","dockerComposeFile":"compose.yaml"}`)
	f.write(t, "compose.yaml", "services: {dev: {image: x, env_file: "+key+"}}")
	if err := projectconfig.Save(f.m.Root, projectconfig.Spec{Compose: json.RawMessage(`{"services":{"${DEVCONTAINER_SERVICE}":{"environment":{"A":"b"}}}}`)}); err != nil {
		t.Fatal(err)
	}
	_, err := f.m.render(t.Context(), f.p, t.TempDir())
	if err == nil || strings.Contains(err.Error(), "secret-value") || !strings.Contains(err.Error(), "outside the project's workspace") {
		t.Error(err)
	}
	f.write(t, "compose.yaml", "services: {dev: {image: x}}")
	if _, err = f.m.render(t.Context(), f.p, f.m.projectDir(f.p)); err == nil || !strings.Contains(err.Error(), "secret-value") {
		t.Error("what is wrong with the project's own files is not said:", err)
	}
}

// Settings of a project on Kubernetes are text, and nothing reads a file for
// them.
func TestKubeProjectHasNoFilesToRead(t *testing.T) {
	m := kubeManager(t, nil)
	t.Cleanup(m.Close)
	secret := filepath.Join(m.Root, "ca.key")
	if err := os.WriteFile(secret, []byte("secret-value"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := m.Register(t.Context(), "web", secret)
	if err == nil {
		if _, err = m.RenderDevcontainer(t.Context(), &api.RenderDevcontainerInput{Handle: p.Id}); err == nil {
			t.Fatal("rendered")
		}
	}
	if strings.Contains(err.Error(), "secret-value") {
		t.Fatal(err)
	}
}
