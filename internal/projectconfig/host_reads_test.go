package projectconfig

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHostReadsNamesWhatASnapshotTakesFromTheHost(t *testing.T) {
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
		files, variables, err := HostReads("/state/"+Filename, []byte(tc.file))
		if err != nil || !slices.Equal(files, tc.files) || !slices.Equal(variables, tc.variables) {
			t.Errorf("%s: %q %q %v", tc.name, files, variables, err)
		}
	}
	if _, _, err := HostReads(Filename, []byte("services: [\n")); err == nil {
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
		files, variables, err := HostReads(filepath.Join(dir, Filename), []byte(file))
		if err != nil {
			t.Fatal(file, err)
		}
		if !strings.Contains(string(spec.Compose), "hunter2") {
			t.Logf("not resolved: %s: %s", file, spec.Compose)
		}
		if len(files)+len(variables) == 0 {
			t.Errorf("nothing is said of %s", file)
		}
	}
}
