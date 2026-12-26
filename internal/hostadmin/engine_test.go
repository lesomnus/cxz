package hostadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/engine"
	"github.com/lesomnus/cxz/internal/settings"
)

type engineFixture struct {
	t       *testing.T
	root    string
	topics  Topics
	running bool
	ops     []string
	fail    string
}

func newEngineFixture(t *testing.T) *engineFixture {
	f := &engineFixture{t: t, root: t.TempDir()}
	f.topics = Topics{"engine": Engine{Root: f.root,
		Publish: func(_ context.Context, op string) error {
			f.ops = append(f.ops, op)
			if op == f.fail {
				return errors.New("it did not start")
			}
			return nil
		},
		Running: func(context.Context) (bool, error) { return f.running, nil },
	}}
	return f
}

func (f *engineFixture) ask(method, path string, body any) (int, string, EngineDocument) {
	f.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.topics.ServeHTTP(w, httptest.NewRequest(method, Prefix+"engine"+path, strings.NewReader(string(data))))
	var v EngineDocument
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, w.Body.String() + w.Header().Get(ChangeHeader), v
}

func (f *engineFixture) get() EngineDocument {
	f.t.Helper()
	status, said, v := f.ask("GET", "", nil)
	if status != 200 {
		f.t.Fatal(status, said)
	}
	return v
}

func (f *engineFixture) put(want int, mode, image, override string) string {
	f.t.Helper()
	status, said, _ := f.ask("PUT", "", engineInput{EngineSettings{mode, image, override}, f.get().Revision})
	if status != want {
		f.t.Fatalf("%s %s %q: %d %s", mode, image, override, status, said)
	}
	return said
}

func TestEngineSettingsAreSavedAndThenApplied(t *testing.T) {
	f := newEngineFixture(t)
	if v := f.get(); v.Mode != "dind" || v.Image != "" || v.DefaultImage == "" || v.Overridden || v.Error != "" {
		t.Fatalf("%+v", v)
	}
	said := f.put(200, "dind", "docker:30-dind", "services:\n  dind:\n    mem_limit: 4g # enough\n")
	if !strings.Contains(said, `image "" to "docker:30-dind"`) || strings.Contains(strings.Split(said, "}")[1], "4g") {
		t.Fatal(said)
	}
	cfg, err := settings.Load(f.root)
	if err != nil || cfg.Docker != (engine.Config{Image: "docker:30-dind", Compose: newOverride}) || len(f.ops) != 0 {
		t.Fatal(cfg.Docker, err, f.ops)
	}
	v := f.get()
	if _, said, _ := f.ask("GET", "", nil); !v.Overridden || v.Error != "" || strings.Contains(said, "enough") {
		t.Fatalf("%+v %s", v, said)
	}
	if status, said, _ := f.ask("POST", "/open", engineRevisionInput{v.Revision}); status != 200 || !strings.Contains(said, "# enough") {
		t.Fatal(status, said)
	}
	if status, _, _ := f.ask("PUT", "", engineInput{EngineSettings{Mode: "off"}, "old"}); status != 409 {
		t.Fatal(status)
	}

	// Never while it interrupts something, unless that is agreed to.
	f.running = true
	revision := f.get().Revision
	if status, said, _ := f.ask("POST", "/apply", engineApply{Revision: revision}); status != 409 || !strings.Contains(said, "agreed to") || len(f.ops) != 0 {
		t.Fatal(status, said, f.ops)
	}
	if status, _, _ := f.ask("POST", "/apply", engineApply{Revision: "old", Interrupt: true}); status != 409 || len(f.ops) != 0 {
		t.Fatal(status, f.ops)
	}
	if status, said, _ := f.ask("POST", "/apply", engineApply{revision, true}); status != 200 || !slices.Equal(f.ops, []string{"up"}) {
		t.Fatal(status, said, f.ops)
	}
	f.running, f.ops = false, nil
	f.put(200, "off", "", "")
	if cfg, _ := settings.Load(f.root); cfg.Docker != (engine.Config{Mode: "off"}) {
		t.Fatal(cfg.Docker)
	}
	if _, err := os.Stat(filepath.Join(f.root, newOverride)); err != nil {
		t.Fatal("the file that was the override is gone", err)
	}
	if status, _, _ := f.ask("POST", "/apply", engineApply{Revision: f.get().Revision}); status != 200 || !slices.Equal(f.ops, []string{"sync", "down"}) {
		t.Fatal(status, f.ops)
	}
	f.ops, f.fail = nil, "down"
	if status, said, _ := f.ask("POST", "/apply", engineApply{Revision: f.get().Revision}); status != 500 || !strings.Contains(said, "it did not start") || !strings.Contains(said, "applied engine settings") {
		t.Fatal(status, said)
	}
	// The file is still what was written here, and so can be again.
	const limits = "services:\n  dind:\n    cpus: 2\n"
	f.put(200, "dind", "", limits)
	f.put(200, "dind", "", "")
	// Once somebody has put something else there it may be anybody's.
	if err := os.WriteFile(filepath.Join(f.root, newOverride), []byte("services:\n  dind:\n    cpus: 8 # mine\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.put(409, "dind", "", limits)
	// Unless it is in use, and so was seen before it was cleared.
	if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: newOverride}}); err != nil {
		t.Fatal(err)
	}
	f.put(200, "dind", "", limits+"# more\n")
}

func TestAnOverrideOfTheHostIsNotReplacedOnceItIsCleared(t *testing.T) {
	f := newEngineFixture(t)
	const limits = "services:\n  dind:\n    cpus: 2\n"
	if err := os.WriteFile(filepath.Join(f.root, newOverride), []byte(limits), 0600); err != nil {
		t.Fatal(err)
	}
	if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: newOverride}}); err != nil {
		t.Fatal(err)
	}
	f.put(200, "dind", "", "")
	f.put(409, "dind", "", limits)
}

// A variable that is named without a value is filled in from where the engine is
// started, and so is one that a value is made of.
func TestABrowserGivesTheEngineNoVariableOfTheHost(t *testing.T) {
	t.Setenv("CXZ_TEST_SECRET", "host-value")
	f := newEngineFixture(t)
	const service = "services:\n  dind:\n"
	for _, text := range []string{
		"    environment: [HOME]\n",
		"    environment: {HOME: }\n",
		"    environment: {A: x, HOME: null}\n",
		"    environment: {A: $HOME}\n",
		"    extra_hosts: ['a:$HOME']\n",
	} {
		if said := f.put(403, "dind", "", service+text); !strings.Contains(said, "(HOME)") || !strings.Contains(said, "on the host only") {
			t.Error(text, said)
		}
	}
	f.put(422, "dind", "", service+"    environment: {A: '${CXZ_TEST_SECRET}'}\n")
	f.put(200, "dind", "", service+"    environment: {A: x, B: '', C: $$HOME}\n")

	// What the host has there stays, and the rest can be edited.
	const own = service + "    environment: [HOME]\n"
	if err := os.WriteFile(filepath.Join(f.root, "own.yaml"), []byte(own), 0600); err != nil {
		t.Fatal(err)
	}
	if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: "own.yaml"}}); err != nil {
		t.Fatal(err)
	}
	f.put(200, "dind", "", own+"    cpus: 2\n")
	f.put(403, "dind", "", service+"    environment: [HOME, CXZ_TEST_SECRET]\n")
}

func TestARefusalOfTheEngineNamesNoFile(t *testing.T) {
	f := newEngineFixture(t)
	if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: "none.yaml"}}); err != nil {
		t.Fatal(err)
	}
	v := f.get()
	status, said, _ := f.ask("POST", "/apply", engineApply{Revision: v.Revision})
	if status != 422 || v.Error == "" || strings.Contains(said+v.Error, f.root) {
		t.Error(status, said, v.Error)
	}
	f.topics = Topics{"engine": Engine{Root: f.root,
		Publish: func(context.Context, string) error { return errors.New("bind source /srv/secret does not exist") },
		Running: func(context.Context) (bool, error) { return false, nil },
	}}
	f.put(200, "dind", "", "services:\n  dind:\n    cpus: 2\n")
	if status, said, _ := f.ask("POST", "/apply", engineApply{Revision: f.get().Revision}); status != 500 || strings.Contains(said, "/srv") {
		t.Error(status, said)
	}
	if err := os.WriteFile(filepath.Join(f.root, settings.Filename), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if status, said, _ := f.ask("PUT", "", engineInput{EngineSettings{Mode: "off"}, "x"}); status != 409 || strings.Contains(said, f.root) {
		t.Error(status, said)
	}
}

func TestABrowserGivesTheEngineNoMoreOfTheHost(t *testing.T) {
	f := newEngineFixture(t)
	const had = "services:\n  dind:\n    volumes:\n      - /srv/cache:/cache\n    cpus: 2\n"
	if err := os.WriteFile(filepath.Join(f.root, "engine.yaml"), []byte(had), 0600); err != nil {
		t.Fatal(err)
	}
	if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: "engine.yaml"}}); err != nil {
		t.Fatal(err)
	}
	for _, override := range []string{
		strings.Replace(had, "/srv/cache", "/", 1),
		had + "    devices: [/dev/sda]\n",
		had + "    command: [sh]\n",
		had + "    cap_add: [ALL]\n",
		had + "    security_opt: [apparmor=unconfined]\n",
		"services:\n  dind:\n    cpus: 2\n", // It would lose the mount.
		had + "    privileged: true\n",
		"services:\n  other: {}\n",
		"services: [",
	} {
		f.put(422, "dind", "", override)
	}
	f.put(422, "dind", "-v /:/host", had)
	f.put(400, "on", "", had)
	f.put(200, "dind", "", strings.Replace(had, "cpus: 2", "cpus: 4", 1))

	// Another file of the host is neither shown nor written.
	secret := filepath.Join(t.TempDir(), "secret.yaml")
	if err := os.WriteFile(secret, []byte("services:\n  dind:\n    environment: {KEY: s3cret}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(f.root, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{secret, "link.yaml", "../x.yaml", "~/x.yaml", "installation.json"} {
		if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: name}}); err != nil {
			t.Fatal(err)
		}
		status, said, v := f.ask("GET", "", nil)
		if status != 200 || v.OverrideLocked == "" || strings.Contains(said, "s3cret") {
			t.Fatal(name, status, said)
		}
		if status, said, _ := f.ask("POST", "/open", engineRevisionInput{v.Revision}); status != 409 || strings.Contains(said, "s3cret") {
			t.Fatal(name, status, said)
		}
		f.put(409, "dind", "", "services:\n  dind:\n    cpus: 1\n")
		f.put(200, "dind", "docker:"+core.ID()[:6], "") // The rest is still editable.
	}

	// Nor is a line of one that is not in order.
	if err := os.WriteFile(filepath.Join(f.root, "engine.yaml"), []byte("services:\n  dind:\n    environment: {KEY: s3cret\n   x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := settings.Save(f.root, settings.Config{Docker: engine.Config{Compose: "engine.yaml"}}); err != nil {
		t.Fatal(err)
	}
	if status, said, v := f.ask("GET", "", nil); status != 200 || v.Error == "" || strings.Contains(said, "s3cret") {
		t.Fatal(status, said)
	}
	if data, _ := os.ReadFile(secret); !strings.Contains(string(data), "s3cret") {
		t.Fatal(string(data))
	}
}
