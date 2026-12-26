package workspace

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/modeldefault"
)

func (m *Manager) GetModelDefaults(context.Context, *api.Empty) (*api.ModelDefaults, error) {
	d, err := modeldefault.Load(m.Root)
	if err != nil {
		return nil, err
	}
	return d.Reply(), nil
}

func (m *Manager) SetModelDefault(_ context.Context, r *api.ModelDefault) (*api.ModelDefaults, error) {
	m.modelsMu.Lock()
	defer m.modelsMu.Unlock()
	d, err := modeldefault.Set(m.Root, r.Agent, r.Model)
	if err != nil {
		return nil, err
	}
	return d.Reply(), nil
}
