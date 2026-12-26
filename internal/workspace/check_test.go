package workspace

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
)

// newCheckRig is a project with a running container, and an image that is not
// here. Every call of docker is noted.
func newCheckRig(t *testing.T, says map[string]string) *startRig {
	r := newImageRig(t, imageConfig, says)
	p := r.project(t)
	p.ContainerID = "c"
	if err := r.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	docker := `#!/bin/sh
echo "$*" >>"$RIG/docker-calls"
case "$1 $2 $3" in
"ps "*) echo c ;;
"inspect --type image") [ -e "$RIG/pulled" ] || exit 1 ;;
"inspect "*) echo '[{"Id":"c","Config":{"Labels":{"cxz.owner":"` + r.Owner + `","cxz.project":"p","devcontainer.local_folder":"` + p.Workspace + `"}},"State":{"Running":true}}]' ;;
"pull --quiet --") echo "$4" >>"$RIG/pulled" ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(r.dir, "docker"), []byte(docker), 0700); err != nil {
		t.Fatal(err)
	}
	return r
}

// check is a change of the project's file to config, and fails the test if it
// leaves a trace on the project, its container or the manager's files.
func (r *startRig) check(t *testing.T, config string, yes bool) error {
	t.Helper()
	was := func() string {
		b, err := json.Marshal(r.project(t))
		if err != nil {
			t.Fatal(err)
		}
		out := string(b)
		_ = filepath.Walk(filepath.Join(r.Root, "projects"), func(path string, _ os.FileInfo, _ error) error {
			out += "\n" + path
			return nil
		})
		return out
	}
	// The directory of what is read for the question is there from the first.
	if err := os.MkdirAll(filepath.Join(r.Root, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	before := was()
	err := r.CheckContainer(t.Context(), &api.ProjectRequest{Workspace: r.id, Config: config, TrustConfig: yes})
	if after := was(); after != before {
		t.Errorf("a check left something:\n%s\nwas\n%s", after, before)
	}
	for _, call := range strings.Split(strings.TrimSpace(r.said("docker-calls")), "\n") {
		if verb, _, _ := strings.Cut(call, " "); verb != "" && verb != "ps" && verb != "inspect" && verb != "pull" {
			t.Errorf("docker was told to %s", call)
		}
	}
	if strings.Contains(r.said("cli"), "up") {
		t.Error("the CLI was told to make a container")
	}
	return err
}

func TestACheckAnswersAsAStartWouldAndDoesNothing(t *testing.T) {
	r := newCheckRig(t, map[string]string{"remote": `{}`, "local": `{}`})
	work := r.project(t).Workspace
	for name, text := range map[string]string{"privileged.json": `{"image":"example.invalid/image:1","privileged":true}`, "plain.json": imageConfig} {
		if err := os.WriteFile(filepath.Join(work, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "devcontainer.json")
	if err := os.WriteFile(outside, []byte(imageConfig), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(work, "link.json")); err != nil {
		t.Fatal(err)
	}

	for _, config := range []string{outside, filepath.Join(work, "link.json")} {
		for _, yes := range []bool{false, true} {
			if err := r.check(t, config, yes); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "outside the project's workspace") {
				t.Errorf("%s: %v", config, err)
			}
		}
	}
	if err := r.check(t, filepath.Join(work, "absent.json"), true); err == nil {
		t.Error("a file that is not there is fine")
	}
	privileged := filepath.Join(work, "privileged.json")
	if err := r.check(t, privileged, false); !configtrust.IsRequired(err) || r.said("pulled") != "" {
		t.Fatal(err, r.said("pulled"))
	}
	if err := r.check(t, privileged, true); err != nil || r.said("pulled") == "" {
		t.Fatal(err, r.said("pulled"))
	}
	// The yes was to that call. The start is told again.
	if err := r.check(t, privileged, false); !configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	if err := r.check(t, filepath.Join(work, "plain.json"), false); err != nil {
		t.Fatal(err)
	}
}

// What an image turns out to add is found out while the old container is there.
func TestACheckGetsTheImageItWasToldToTrust(t *testing.T) {
	r := newCheckRig(t, map[string]string{"remote": `{}`, "local": `{"privileged":true}`})
	if err := r.check(t, "", false); !configtrust.IsRequired(err) || !strings.Contains(err.Error(), `"/image/privileged"`) || r.said("pulled") == "" {
		t.Fatal(err, r.said("pulled"))
	}
	if err := r.check(t, "", true); err != nil {
		t.Fatal(err)
	}
}

func TestACheckOfAPod(t *testing.T) {
	m := kubeManager(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Error("the cluster was asked:", r.Method, r.URL) }))
	t.Cleanup(m.Close)
	if _, err := m.kubeRegister(t.Context(), "web", `{"image":"node:24","pod_template":{"spec":{"hostNetwork":true}}}`); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckContainer(t.Context(), &api.ProjectRequest{Workspace: "web"}); !configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	if err := m.CheckContainer(t.Context(), &api.ProjectRequest{Workspace: "web", TrustConfig: true}); err != nil {
		t.Fatal(err)
	}
}

// A label of an image is the Dev Container CLI's to act on. A pod is made
// without it, so neither the project's image nor one that its pod_template names
// is looked at, and nothing is said about them.
func TestAPodIsNotAskedAboutItsImages(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"docker", "devcontainer"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho \"$0 $*\" >>"+dir+"/calls\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := kubeManager(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Error("the cluster was asked:", r.Method, r.URL) }))
	t.Cleanup(m.Close)
	for name, spec := range map[string]string{"quiet": ``, "asks": `"hostNetwork":true,`} {
		if _, err := m.kubeRegister(t.Context(), name, `{"image":"example.invalid/image:1","pod_template":{"spec":{`+spec+`"containers":[{"name":"db","image":"example.invalid/db:1"}]}}}`); err != nil {
			t.Fatal(err)
		}
		err := m.CheckContainer(t.Context(), &api.ProjectRequest{Workspace: name})
		if configtrust.IsRequired(err) != (spec != "") || err != nil && strings.Contains(err.Error(), "image") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "calls")); len(b) > 0 {
		t.Errorf("an image was looked at: %s", b)
	}
}
