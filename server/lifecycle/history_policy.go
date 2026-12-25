package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historywire"
	"github.com/lesomnus/cxz/resource"
)

// The budgets belong to the installation, so they are read and written here
// rather than per session. They bound cxz's own records only; provider context
// is untouched. See docs/history.md.

func (s InstallationServer) Retention(ctx context.Context, _ *resource.RetentionRequest) (*resource.HistoryPolicy, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.GetHistoryPolicy(ctx, &api.Empty{})
	return historyPolicy(out, err)
}

func (s InstallationServer) SaveRetention(ctx context.Context, r *resource.SaveRetentionRequest) (*resource.HistoryPolicy, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.SetHistoryPolicy(ctx, historywire.FromResource(r.GetRetention()))
	return historyPolicy(out, err)
}

func historyPolicy(v *api.HistoryPolicy, err error) (*resource.HistoryPolicy, error) {
	if err != nil {
		return nil, err
	}
	return historywire.ToResource(v), nil
}
