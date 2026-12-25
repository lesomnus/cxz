package webui

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The Manager's own policy file, saved and read as the Manager does, for three
// projects of which one takes a save.

func (f fixtureInstallation) Retention(context.Context, *resource.RetentionRequest) (*resource.HistoryPolicy, error) {
	p, err := historypolicy.Load(f.policies)
	if err != nil {
		return nil, err
	}
	return historywire.ToResource(historywire.FromPolicy(p)), nil
}

func (f fixtureInstallation) SaveRetention(_ context.Context, r *resource.SaveRetentionRequest) (*resource.HistoryPolicy, error) {
	stored, err := historypolicy.Load(f.policies)
	if err != nil {
		return nil, err
	}
	p := historywire.ToPolicy(historywire.FromResource(r.GetRetention()), stored)
	if err = historypolicy.Save(f.policies, p); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	v := historywire.FromPolicy(p)
	v.Targets = []*api.RetentionTarget{
		{Project: "demo", State: "applied"},
		{Project: "website", State: "outdated"},
		{Project: "tools", State: "failed", Message: "connection refused"},
	}
	return historywire.ToResource(v), nil
}
