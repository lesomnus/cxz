package purge

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/projectid"
)

const (
	testProject = "01890a5d-ac96-774b-8cce-b302099a8057"
	testLegacy  = "0123456789abcdef01234567"
)

func compose(kind, name, project, volume string) map[string]any {
	labels := map[string]string{composeProject: project}
	if volume != "" {
		labels[composeVolume] = volume
	}
	item := map[string]any{"Name": name, "Labels": labels}
	if kind == "network" {
		item["Id"] = name + "-id"
	} else {
		item["CreatedAt"] = "today"
	}
	return item
}

func names(p Plan, group string) []string {
	var out []string
	for _, t := range p.Targets {
		if t.Group == group {
			out = append(out, t.Name)
		}
	}
	slices.Sort(out)
	return out
}

func TestComposeResourcesOfThisInstallationOnly(t *testing.T) {
	root, f := setup(t)
	mine, legacy := projectid.ComposeName(testOwner, testProject), projectid.ComposeName(testOwner, testLegacy)
	network := func(name, project string) {
		f.items["network:"+name+"-id"] = compose("network", name, project, "")
	}
	volume := func(name, project, declared string) {
		f.items["volume:"+name] = compose("volume", name, project, declared)
	}
	network(mine+"_default", mine)
	volume(mine+"_command.history", mine, "command.history")
	volume("cxz-go-cache-mod", mine, "go.cache.mod")
	volume("cxz-go-cache-build", mine, "go.cache.bin")
	kept := []string{}
	keep := func(kind, name, project, declared string) {
		id := name
		if kind == "network" {
			network(name, project)
			id += "-id"
		} else {
			volume(name, project, declared)
		}
		kept = append(kept, kind+":"+id)
	}
	other := projectid.ComposeName("ffffffffffff000000000000", testProject)
	keep("network", other+"_default", other, "")
	keep("network", "web_default", "web", "")
	// Names that only begin like this installation's.
	keep("network", legacy+"_default", legacy, "")
	keep("network", "tools", projectid.ComposeName(testOwner, "tools"), "")
	keep("network", "longer", mine+"-extra", "")
	keep("network", "upper", projectid.ComposeName(testOwner, strings.ToUpper(testProject)), "")
	keep("network", "bare", projectid.ComposeName(testOwner, ""), "")
	keep("volume", other+"_command.history", other, "command.history")
	// The project's own data, which its own Compose file declares.
	keep("volume", mine+"_pgdata", mine, "pgdata")
	// A default's name on something else, and a default pinned to another name.
	keep("volume", "somebody-history", mine, "command.history")
	keep("volume", "company-go-cache", mine, "go.cache.mod")

	p, err := Discover(t.Context(), root, f.run)
	if err != nil {
		t.Fatal(err)
	}
	for group, want := range map[string][]string{
		"networks": {mine + "_default", "project-network"},
		"projects": {mine + "_command.history", "project"},
		"tools":    {"cxz-go-cache-build", "cxz-go-cache-mod"},
	} {
		slices.Sort(want)
		if got := names(p, group); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", group, got, want)
		}
	}
	if err = Execute(t.Context(), p, all(), f.run, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(f.items) != len(kept) {
		t.Errorf("left %d of %d", len(f.items), len(kept))
	}
	for _, key := range kept {
		if f.items[key] == nil {
			t.Error("deleted", key)
		}
	}
}

func TestAShortOwnerOwnsNoComposeProject(t *testing.T) {
	for _, owner := range []string{"", "1234567890a"} {
		name := "cxz-" + owner + "-" + testProject
		if ownCompose(name, owner) || composeGroup("network", name+"_default", map[string]string{composeProject: name}, owner) != "" {
			t.Errorf("%q owns %s", owner, name)
		}
	}
	if owner := testOwner[:12]; !ownCompose(projectid.ComposeName(owner, testProject), owner) {
		t.Error("an owner just long enough was refused")
	}
}

func TestSharedCacheInUseElsewhereIsKept(t *testing.T) {
	root, f := setup(t)
	mine := projectid.ComposeName(testOwner, testProject)
	f.items["volume:cxz-go-cache-mod"] = compose("volume", "cxz-go-cache-mod", mine, "go.cache.mod")
	f.items["container:agent-id"]["volume"] = "cxz-go-cache-mod"
	p, err := Discover(t.Context(), root, f.run)
	if err != nil || !slices.Equal(names(p, "tools"), []string{"cxz-go-cache-mod"}) {
		t.Fatal("this installation's own container kept the cache:", names(p, "tools"), err)
	}
	f.items["container:other-id"] = map[string]any{"Id": "other-id", "Name": "/other", "volume": "cxz-go-cache-mod", "Config": map[string]any{"Labels": map[string]string{"cxz.owner": "ffffffffffff000000000000"}}}
	if p, err = Discover(t.Context(), root, f.run); err != nil || len(names(p, "tools")) != 0 || len(p.Preserved) != 1 || !strings.Contains(p.Preserved[0], "other") {
		t.Fatal(names(p, "tools"), p.Preserved, err)
	}
	if err = Execute(t.Context(), p, all(), f.run, io.Discard); err != nil {
		t.Fatal(err)
	}
	if f.items["volume:cxz-go-cache-mod"] == nil || f.items["container:other-id"] == nil || len(f.items) != 2 {
		t.Fatal(f.items)
	}
}

func TestComposeResourceIsCheckedAgainBeforeDeletion(t *testing.T) {
	mine := projectid.ComposeName(testOwner, testProject)
	key := "network:" + mine + "_default-id"
	for name, change := range map[string]func(map[string]any){
		"relabelled": func(v map[string]any) { v["Labels"] = map[string]string{composeProject: "web"} },
		"attached":   func(v map[string]any) { v["Containers"] = map[string]any{"x": map[string]any{"Name": "stranger"}} },
	} {
		t.Run(name, func(t *testing.T) {
			root, f := setup(t)
			f.items[key] = compose("network", mine+"_default", mine, "")
			p, err := Discover(t.Context(), root, f.run)
			if err != nil {
				t.Fatal(err)
			}
			change(f.items[key])
			if err := Execute(t.Context(), p, all(), f.run, io.Discard); err == nil || f.items[key] == nil {
				t.Fatal("deleted", err)
			}
			if _, err := os.Stat(filepath.Join(root, "installation.json")); err != nil {
				t.Fatal("locator lost")
			}
		})
	}
}

// The list purge selects by is the built-in devcontainer's, and has to stay so.
func TestDefaultVolumesAreTheBuiltinTemplates(t *testing.T) {
	template, err := projectconfig.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Volumes map[string]struct{ Name string }
	}
	if err = yaml.Unmarshal(template.Files["docker-compose.yaml"].Data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Volumes) != len(defaultVolumes) {
		t.Fatal(file.Volumes)
	}
	for declared, v := range file.Volumes {
		if got, ok := defaultVolumes[declared]; !ok || got.name != v.Name {
			t.Errorf("%s: %+v, template has %q", declared, got, v.Name)
		}
	}
}

func TestLocalFilesCxzWrites(t *testing.T) {
	root, f := setup(t)
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"web.json", "web-token", "web-hub-token", "web-installation.json", "web-connections.json", "web-identity.json",
		"relay-installation.json", "rollout.lock", "settings.lock", "cxz-update.json", "frontend-1234-ready.json"} {
		write(name)
	}
	for _, name := range []string{"configuration-editor", "web-audit", "connections", "recordings"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	kept := []string{"docker-compose.yaml", "settings.json", "settings.jsonm", "frontend-notes.json", "web-token.bak", "web.json.old"}
	for _, name := range kept {
		write(name)
	}
	for _, name := range []string{"devcontainer", "share", "hub"} {
		kept = append(kept, name)
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Discover(t.Context(), root, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Preserved) != len(kept) {
		t.Error("preserved", p.Preserved)
	}
	if err = Execute(t.Context(), p, all(), f.run, io.Discard); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	slices.Sort(kept)
	if !slices.Equal(left, kept) {
		t.Errorf("left %q, want %q", left, kept)
	}
}
