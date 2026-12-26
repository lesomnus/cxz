package tui

import (
	"context"

	"github.com/lesomnus/cxz/api"
)

func (m *model) connectionRef() string {
	if s := m.current(); s != nil {
		return s.Id
	}
	if m.project != nil {
		return m.project.Id
	}
	return ""
}
func (m *model) contextFor(ref string) context.Context {
	if c, ok := m.client.(interface {
		ContextFor(context.Context, string) context.Context
	}); ok {
		return c.ContextFor(m.ctx, ref)
	}
	return m.ctx
}
func (m *model) localProject(p *api.Project) *api.Project {
	if c, ok := m.client.(interface {
		LocalProject(*api.Project) *api.Project
	}); ok {
		return c.LocalProject(p)
	}
	return p
}
