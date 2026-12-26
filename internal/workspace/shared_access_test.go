package workspace

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/projectconfig"
)

func TestSharedAccessSaysWhatTheInstallationsFilesReach(t *testing.T) {
	t.Setenv("CXZ_TEST_SECRET", "hunter2")
	builtin, err := projectconfig.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	compose := func(s string) projectconfig.Spec {
		spec, err := projectconfig.SnapshotFile(filepath.Join(t.TempDir(), projectconfig.Filename), []byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return spec
	}
	template := func(files ...string) projectconfig.Spec {
		out := &projectconfig.DefaultTemplate{Files: map[string]projectconfig.TemplateFile{}}
		for ; len(files) > 0; files = files[2:] {
			out.Files[files[0]] = projectconfig.TemplateFile{Data: []byte(files[1])}
		}
		return projectconfig.Spec{Template: out}
	}
	const composed = `{"dockerComposeFile":"c.yaml","service":"dev","workspaceFolder":"/w"}`
	for _, tc := range []struct {
		name string
		spec projectconfig.Spec
		// Each is in one line of the answer, and there are no other lines.
		want []string
	}{
		{"nothing", projectconfig.Spec{}, nil},
		{"the built-in template", projectconfig.Spec{Template: builtin}, nil},
		{"limits and a cache", compose("services:\n  ${DEVCONTAINER_SERVICE}:\n    cpus: 2\n    volumes: [cache:/cache]\nvolumes: {cache: {}}\n"), nil},
		{"mounts", compose("services:\n  ${DEVCONTAINER_SERVICE}:\n    volumes: ['/:/host', '/x/$$y:/y']\n"), []string{`mounts a host path outside the workspace: "/"`, `"/x/$y"`}},
		{"a privileged service", compose("services:\n  a: {privileged: true, cap_add: [NET_ADMIN]}\n"), []string{"privileged container requested", "NET_ADMIN"}},
		{"the installation's volume", compose("services: {}\nvolumes: {s: {external: true, name: cxz-" + strings.Repeat("o", 24) + "-state}}\n"), []string{"a volume of the cxz installation"}},
		{"an image template", template("devcontainer.json", `{"image":"x","runArgs":["-v","/:/host"],"mounts":["type=bind,source=${localEnv:CXZ_TEST_SECRET},target=/x"]}`), []string{`outside the workspace: "/"`, "${localEnv:CXZ_TEST_SECRET}"}},
		{"a Compose template", template("devcontainer.json", composed, "c.yaml", "services:\n  dev:\n    image: x\n    volumes: ['${cxz:workspace}:/w', '/${CXZ_TEST_SECRET}:/x', './data:/d', /etc:/etc]\n"), []string{"/${CXZ_TEST_SECRET}", `"/etc"`}},
		{"a template that includes", template("devcontainer.json", composed, "c.yaml", "include: [/etc/shadow]\nservices: {dev: {image: x}}\n"), []string{"bring in others: include"}},
		{"a template of a file elsewhere", template("devcontainer.json", `{"dockerComposeFile":"/etc/shadow","service":"dev","workspaceFolder":"/w","privileged":true}`), []string{"/privileged", "bring in others: /etc/shadow"}},
	} {
		got, err := SharedAccess(t.Context(), tc.spec, strings.Repeat("o", 24), "tools")
		if err != nil {
			t.Error(tc.name, err)
		}
		all := strings.Join(got, "\n")
		if len(got) != len(tc.want) || strings.Contains(all, "hunter2") || strings.Contains(all, "cxz-template-") {
			t.Errorf("%s: %d lines:\n%s", tc.name, len(got), all)
		}
		for _, want := range tc.want {
			if !strings.Contains(all, want) {
				t.Errorf("%s: no %s in\n%s", tc.name, want, all)
			}
		}
	}
}
