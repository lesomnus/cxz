package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
)

func (s InstallationServer) ModelDefaults(ctx context.Context, _ *resource.ModelDefaultsRequest) (*resource.InstallationModelDefaults, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	return modelDefaults(s.shared.runtime.GetModelDefaults(ctx, &api.Empty{}))
}

func (s InstallationServer) SaveModelDefault(ctx context.Context, r *resource.SaveModelDefaultRequest) (*resource.InstallationModelDefaults, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	return modelDefaults(s.shared.runtime.SetModelDefault(ctx, &api.ModelDefault{Agent: r.GetAgent(), Model: r.GetModel()}))
}

func modelDefaults(v *api.ModelDefaults, err error) (*resource.InstallationModelDefaults, error) {
	if err != nil {
		return nil, err
	}
	out := resource.InstallationModelDefaults_builder{}
	for _, d := range v.Items {
		out.Items = append(out.Items, resource.ModelDefault_builder{Agent: &d.Agent, Model: &d.Model}.Build())
	}
	return out.Build(), nil
}
