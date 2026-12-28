package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/proto"
)

// Resources answers what CPU and memory a project on Kubernetes wants and has.
func (s ProjectServer) Resources(ctx context.Context, r *resource.ProjectResourcesRequest) (*resource.ProjectResources, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil { // it asks the cluster
		return nil, err
	}
	p, err := s.ProjectServiceServer.Get(ctx, resource.ProjectGetRequest_builder{Ref: r.GetRef(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return nil, err
	}
	return projectResources(s.shared.runtime.GetProjectResources(ctx, &api.ProjectResourcesInput{Workspace: projectid.String(p.GetId())}))
}

// SetResources saves them for the project's later pods and applies them to the
// one it has, as far as it is asked to.
func (s ProjectServer) SetResources(ctx context.Context, r *resource.ProjectSetResourcesRequest) (*resource.ProjectResources, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil {
		return nil, err
	}
	p, err := s.ProjectServiceServer.Get(ctx, resource.ProjectGetRequest_builder{Ref: r.GetRef(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return nil, err
	}
	in := &api.ProjectResourcesChange{Workspace: projectid.String(p.GetId()), ClientId: r.GetClientId(), Apply: api.ProjectResourcesApply(r.GetApply())}
	if r.HasRequests() {
		in.Requests = &api.ProjectResourceMapChange{Inherit: r.GetRequests().GetInherit(), Values: r.GetRequests().GetValues()}
	}
	if r.HasLimits() {
		in.Limits = &api.ProjectResourceMapChange{Inherit: r.GetLimits().GetInherit(), Values: r.GetLimits().GetValues()}
	}
	return projectResources(s.shared.runtime.SetProjectResources(ctx, in))
}

// The two messages are the same on the wire, field for field.
func projectResources(v *api.ProjectResources, err error) (*resource.ProjectResources, error) {
	if err != nil {
		return nil, err
	}
	b, err := proto.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := &resource.ProjectResources{}
	return out, proto.Unmarshal(b, out)
}
