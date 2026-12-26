// Package modeldefault is the model an installation's new sessions start with,
// one for each agent. The manager keeps it, so every client of the installation
// starts from the same one; a client's own settings come before it.
package modeldefault

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/settings"
)

const Filename = "model-defaults.json"

// Agents are those that can have a default, in the order they are listed.
var Agents = []string{"claude", "codex"}

// Defaults has the model of each agent that has one.
type Defaults map[string]string

func (d Defaults) validate() error {
	for agent, model := range d {
		if agent != "claude" && agent != "codex" {
			return fmt.Errorf("unknown agent %q", agent)
		}
		if err := settings.ValidateModel(model); err != nil {
			return err
		}
	}
	return nil
}

func Load(root string) (Defaults, error) {
	path := filepath.Join(root, Filename)
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Defaults{}, nil
	}
	if err != nil {
		return nil, err
	}
	d := Defaults{}
	if err = json.Unmarshal(b, &d); err == nil {
		err = d.validate()
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return d, nil
}

// Set changes one agent's default; an empty model takes it away. The caller
// keeps others from saving at the same time.
func Set(root, agent, model string) (Defaults, error) {
	if err := (Defaults{agent: model}).validate(); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	d, err := Load(root)
	if err != nil {
		return nil, err
	}
	if d == nil {
		d = Defaults{}
	}
	if model == "" {
		delete(d, agent)
	} else {
		d[agent] = model
	}
	return d, core.WriteJSON(filepath.Join(root, Filename), d)
}

func (d Defaults) Reply() *api.ModelDefaults {
	out := &api.ModelDefaults{}
	for _, agent := range Agents {
		if model := d[agent]; model != "" {
			out.Items = append(out.Items, &api.ModelDefault{Agent: agent, Model: model})
		}
	}
	return out
}

type Client interface {
	GetModelDefaults(context.Context, *api.Empty, ...grpc.CallOption) (*api.ModelDefaults, error)
}

// For is the model a new session of an agent starts with when nobody named one:
// what this client's settings say, or else the installation's. A manager older
// than the call has none, and neither has a project's own runtime.
func For(ctx context.Context, client Client, agent string) (string, error) {
	if model := settings.From(ctx).Model(agent); model != "" {
		return model, nil
	}
	reply, err := client.GetModelDefaults(ctx, &api.Empty{})
	switch status.Code(err) {
	case codes.OK:
	case codes.Unimplemented, codes.FailedPrecondition:
		return "", nil
	default:
		return "", fmt.Errorf("read the installation's default model: %w", err)
	}
	for _, v := range reply.GetItems() {
		if v.GetAgent() == agent {
			return v.GetModel(), nil
		}
	}
	return "", nil
}
