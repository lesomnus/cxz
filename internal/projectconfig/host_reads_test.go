package projectconfig

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHostUsesNamesWhatASnapshotTakesFromTheHost(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		files      []string
		variables  []string
	}{
		{"nothing", "# a comment\n", nil, nil},
		{"a service", "services:\n  ${DEVCONTAINER_SERVICE}:\n    environment: {A: b, C: '$$HOME'}\n    volumes: [/etc:/etc]\n    env_file: x.env\n", nil, nil},
		{"include", "include: [other.yaml, {path: a.yaml, env_file: b.env}]\n", []string{`include {"env_file":"b.env","path":"a.yaml"}`, `include {"path":"other.yaml"}`}, nil},
		{"a merged include", "x-a: &a\n  include: [other.yaml]\n<<: *a\n", []string{`include {"path":"other.yaml"}`}, nil},
		{"extends", "services:\n  a: {extends: {service: b, file: other.yaml}}\n  c: {extends: a}\n", []string{`extends "/state/other.yaml"`}, nil},
		{"variables", "services:\n  a:\n    image: ${A:-$B}\n    command: $C\n    environment: [D, E=f]\n  b:\n    environment: {F: null}\nsecrets:\n  s: {environment: G}\nconfigs:\n  c: {environment: H}\n",
			nil, []string{"A", "B", "C", "D", "F", "G", "H"}},
	} {
		use, err := HostUses("/state/"+Filename, []byte(tc.file))
		if err != nil || !slices.Equal(use.Files, tc.files) || !slices.Equal(use.Variables, tc.variables) {
			t.Errorf("%s: %q %q %v", tc.name, use.Files, use.Variables, err)
		}
	}
	if _, err := HostUses(Filename, []byte("services: [\n")); err == nil {
		t.Error("a broken file was read")
	}
}

// Whatever way a variable gets into a snapshot, it is among those.
func TestNoVariableIsSnapshotUnseen(t *testing.T) {
	t.Setenv("CXZ_TEST_SECRET", "hunter2")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "other.yaml"), []byte("services: {o: {image: '$CXZ_TEST_SECRET'}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{
		"services: {a: {image: '${CXZ_TEST_SECRET}'}}",
		"services: {a: {environment: [CXZ_TEST_SECRET]}}",
		"services: {a: {labels: {x: '${NONE:-${CXZ_TEST_SECRET}}'}}}",
		"services: {a: {labels: ['x=$$$CXZ_TEST_SECRET']}}",
		"secrets: {s: {environment: CXZ_TEST_SECRET}}",
		"configs: {s: {environment: CXZ_TEST_SECRET}}",
		"include: [other.yaml]",
		"services: {a: {extends: {file: other.yaml, service: o}}}",
	} {
		spec, err := SnapshotFile(filepath.Join(dir, Filename), []byte(file))
		if err != nil {
			t.Fatal(file, err)
		}
		use, err := HostUses(filepath.Join(dir, Filename), []byte(file))
		if err != nil {
			t.Fatal(file, err)
		}
		if !strings.Contains(string(spec.Compose), "hunter2") {
			t.Logf("not resolved: %s: %s", file, spec.Compose)
		}
		if len(use.Files)+len(use.Variables) == 0 {
			t.Errorf("nothing is said of %s", file)
		}
	}
}

func TestCommandsAreNamedWhereverTheyAre(t *testing.T) {
	const provider = "services: {a: {provider: {type: ./plugin}}}"
	use, err := HostUses(Filename, []byte(provider))
	if err != nil || !slices.Equal(use.Commands, []string{`provider {"type":"./plugin"}`}) {
		t.Fatal(use, err)
	}
	template := func(files ...string) *DefaultTemplate {
		out := &DefaultTemplate{Files: map[string]TemplateFile{}}
		for ; len(files) > 0; files = files[2:] {
			out.Files[files[0]] = TemplateFile{Data: []byte(files[1])}
		}
		return out
	}
	for _, tc := range []struct {
		template *DefaultTemplate
		want     HostUse
	}{
		{nil, HostUse{}},
		{template("devcontainer.json", `{"image":"x","initializeCommand":["a","b"]}`), HostUse{Commands: []string{`initializeCommand ["a","b"]`}}},
		{template("devcontainer.json", `{"dockerComposeFile":"./x/c.yaml"}`, "x/c.yaml", provider), HostUse{Commands: []string{`provider {"type":"./plugin"}`}}},
		{template("devcontainer.json", `{"dockerComposeFile":["c.yaml","/etc/shadow"]}`, "c.yaml", "include: [/etc/x]\nservices: {a: {image: $A, volumes: ['${cxz:workspace}:/w']}}\n"),
			HostUse{Files: []string{`include {"path":"/etc/x"}`, `dockerComposeFile "/etc/shadow"`}, Variables: []string{"A"}}},
	} {
		got, err := tc.template.HostUses()
		if err != nil || !slices.Equal(got.Files, tc.want.Files) || !slices.Equal(got.Variables, tc.want.Variables) || !slices.Equal(got.Commands, tc.want.Commands) {
			t.Errorf("%+v is not %+v: %v", got, tc.want, err)
		}
	}
	builtin, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if use, err = builtin.HostUses(); err != nil || len(use.Files)+len(use.Variables)+len(use.Commands) != 0 {
		t.Fatal(use, err)
	}
}

// Compose reads a file of variables when it makes a container, and not here.
func TestASnapshotDoesNotHoldAnEnvironmentFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.env"), []byte("A=hunter2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	spec, err := SnapshotFile(filepath.Join(dir, Filename), []byte("services: {a: {image: x, env_file: x.env, label_file: x.env}}\nsecrets: {s: {file: x.env}}\n"))
	if err != nil || strings.Contains(string(spec.Compose), "hunter2") {
		t.Fatal(string(spec.Compose), err)
	}
}
