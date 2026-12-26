package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/proto"
)

func (s InstallationServer) RepositoryInstructions(ctx context.Context, _ *resource.RepositoryInstructionsRequest) (*resource.RepositoryInstructionsPolicy, error) {
	return repositoryPolicy(s.shared.runtime.GetRepositoryInstructions(ctx, &api.Empty{}))
}

func (s InstallationServer) SaveRepositoryInstructions(ctx context.Context, r *resource.SaveRepositoryInstructionsRequest) (*resource.RepositoryInstructionsPolicy, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	in := &api.RepositoryInstructionsInput{}
	if r.HasProject() {
		project, err := s.runtimeProject(ctx, resource.ProjectRef_builder{Id: r.GetProject()}.Build())
		if err != nil {
			return nil, err
		}
		in.Project = project
	}
	if r.HasEnabled() {
		in.Enabled = proto.Bool(r.GetEnabled())
	}
	return repositoryPolicy(s.shared.runtime.SetRepositoryInstructions(ctx, in))
}

func repositoryPolicy(v *api.RepositoryInstructions, err error) (*resource.RepositoryInstructionsPolicy, error) {
	if err != nil {
		return nil, err
	}
	out := resource.RepositoryInstructionsPolicy_builder{Enabled: &v.Enabled}
	for _, p := range v.Projects {
		out.Projects = append(out.Projects, resource.RepositoryInstructionsPolicy_Decision_builder{Project: projectid.Bytes(p.Project), Enabled: &p.Enabled}.Build())
	}
	return out.Build(), nil
}

// InspectRepository is asked of a manager by its clients, and of a project's
// runtime by the manager, which names no project: the runtime has only one.
func (s InstallationServer) InspectRepository(ctx context.Context, r *resource.InspectRepositoryRequest) (*resource.RepositoryContents, error) {
	in := &api.SkillsInput{Session: r.GetSession()}
	if in.Session == "" && r.HasProject() {
		project, err := s.runtimeProject(ctx, resource.ProjectRef_builder{Id: r.GetProject()}.Build())
		if err != nil {
			return nil, err
		}
		in.Project = project
	}
	v, err := s.shared.runtime.InspectRepository(ctx, in)
	if err != nil {
		return nil, err
	}
	out := resource.RepositoryContents_builder{State: &v.State}
	for _, i := range v.Items {
		out.Items = append(out.Items, resource.RepositoryContents_Item_builder{
			Kind: &i.Kind, Name: &i.Name, Description: &i.Description, Path: &i.Path, ShadowedBy: &i.ShadowedBy, Note: &i.Note, Delivered: &i.Delivered,
		}.Build())
	}
	return out.Build(), nil
}
