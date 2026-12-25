package purge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/projectid"
)

const (
	composeProject = "com.docker.compose.project"
	composeVolume  = "com.docker.compose.volume"
)

// The volumes the built-in devcontainer declares. Compose creates and labels
// them, so they carry no owner of cxz's own. Volumes that only a repository's or
// an installation's own Compose file declares are somebody's data and are not
// here: those stay.
var defaultVolumes = map[string]struct {
	// name is what the volume is pinned to, empty for one Compose prefixes.
	name, group string
}{
	"command.history": {"", "projects"},
	"go.cache.mod":    {"cxz-go-cache-mod", "tools"},
	"go.cache.bin":    {"cxz-go-cache-build", "tools"},
}

// ownCompose reports a Compose project that this installation named: its owner's
// prefix and then a project ID, nothing looser.
func ownCompose(name, owner string) bool {
	if len(owner) < 12 {
		return false // no prefix that would be this installation's alone
	}
	id, ok := strings.CutPrefix(name, projectid.ComposeName(owner, ""))
	if !ok {
		return false
	}
	if projectid.Legacy(id) {
		return id == strings.ToLower(id)
	}
	_, err := uuid.Parse(id)
	return err == nil && projectid.Canonical(id) == id
}

// composeGroup answers the cleanup group of what Compose made for a project of
// this installation, and nothing for whatever else is on the engine.
func composeGroup(kind, name string, labels map[string]string, owner string) string {
	project := labels[composeProject]
	if !ownCompose(project, owner) {
		return ""
	}
	switch kind {
	case "network":
		return "networks"
	case "volume":
		declared := labels[composeVolume]
		v, ok := defaultVolumes[declared]
		if ok && (v.name == name || v.name == "" && name == project+"_"+declared) {
			return v.group
		}
	}
	return ""
}

func composeCandidates(ctx context.Context, d Docker, kind, owner string) ([]string, error) {
	id := map[string]string{"network": ".ID", "volume": ".Name"}[kind]
	raw, err := d(ctx, kind, "ls", "--filter", "label="+composeProject, "--format", "{{"+id+`}} {{.Label "`+composeProject+`"}}`)
	if err != nil {
		return nil, err
	}
	var out []string
	for line := range strings.Lines(string(raw)) {
		if f := strings.Fields(line); len(f) == 2 && ownCompose(f[1], owner) {
			out = append(out, f[0])
		}
	}
	return out, nil
}

// foreignUser names a container that uses the volume and that purge would not
// remove. The caches are one for the machine, so another installation's project
// can be on them.
func foreignUser(ctx context.Context, d Docker, volume, owner string) (string, error) {
	raw, err := d(ctx, "ps", "-aq", "--filter", "volume="+volume)
	if err != nil {
		return "", err
	}
	for _, id := range strings.Fields(string(raw)) {
		raw, err := d(ctx, "container", "inspect", id)
		if err != nil {
			return "", err
		}
		var v []struct {
			Name   string
			Config struct{ Labels map[string]string }
		}
		if json.Unmarshal(raw, &v) != nil || len(v) != 1 {
			return "", fmt.Errorf("invalid container inspection")
		}
		if v[0].Config.Labels["cxz.owner"] != owner {
			return strings.TrimPrefix(v[0].Name, "/"), nil
		}
	}
	return "", nil
}
