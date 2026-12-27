package versionpin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/core"
)

const (
	ModeSelf         = "self"
	ModeManual       = "manual"
	ModeHub          = "hub"
	updatePolicyFile = "cxz-update-policy.json"
)

// UpdatePolicy is the host's choice of who starts an update. A pin saves the
// whole policy so clearing it restores the exact hub the host consented to.
type UpdatePolicy struct {
	Mode string `json:"mode"`
	Hub  string `json:"hub,omitempty"`
}

func (p UpdatePolicy) Active() bool { return p.Mode == ModeSelf }

func (p UpdatePolicy) validate() error {
	switch p.Mode {
	case ModeSelf, ModeManual:
		if p.Hub != "" {
			return errors.New("only hub update mode takes a hub origin")
		}
	case ModeHub:
		origin, err := attach.ParseOrigin(p.Hub)
		if err != nil || origin != p.Hub {
			return errors.New("hub update mode requires a valid hub origin")
		}
	default:
		return errors.New("update mode must be self, hub or manual")
	}
	return nil
}

// ReadUpdatePolicy defaults a new installation to automatic updates. An
// unreadable or malformed policy never silently enables automatic updates.
func ReadUpdatePolicy(root string) (UpdatePolicy, error) {
	b, err := os.ReadFile(filepath.Join(root, updatePolicyFile))
	if os.IsNotExist(err) {
		return UpdatePolicy{Mode: ModeSelf}, nil
	}
	if err != nil {
		return UpdatePolicy{}, err
	}
	var p UpdatePolicy
	if err := json.Unmarshal(b, &p); err != nil {
		return UpdatePolicy{}, err
	}
	if err := p.validate(); err != nil {
		return UpdatePolicy{}, err
	}
	return p, nil
}

func WriteUpdatePolicy(root string, p UpdatePolicy) error {
	if err := p.validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	return core.WriteJSON(filepath.Join(root, updatePolicyFile), p)
}
