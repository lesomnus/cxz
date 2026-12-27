package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Refuse a different storage layout before touching resources. Silently
// ignoring an old volume reference would make an empty state look current.
func (p *Project) UnmarshalJSON(data []byte) error {
	type manifest Project
	var row struct {
		manifest
		Volume string
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	if row.Volume != "" {
		return errors.New("project requires a fresh installation with manager-owned storage")
	}
	*p = Project(row.manifest)
	return nil
}

// Only this project's directory of the manager-owned volume is visible.
func (m *Manager) stateMount(p *Project, target string, write bool) memoryMount {
	_, subpath := m.projectState(p.ID)
	// The manager's volume carries the owner label and no project label, which
	// is what the ownership check compares against; the project is named by the
	// subpath rather than by a label of its own.
	return memoryMount{volume: m.StateVolume, target: target, subpath: subpath, write: write}
}

func (m *Manager) stateLocation(p *Project) string {
	_, subpath := m.projectState(p.ID)
	return "volume:" + m.StateVolume + "/" + subpath
}

func (m *Manager) readRuntime(ctx context.Context, p *Project) ([]byte, error) {
	if m.kube != nil {
		return m.kubeReadRuntime(ctx, p)
	}
	dir, _ := m.projectState(p.ID)
	b, err := os.ReadFile(filepath.Join(dir, "runtime.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}
