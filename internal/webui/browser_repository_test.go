package webui

import (
	"context"

	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/proto"
)

func (f fixtureInstallation) RepositoryInstructions(context.Context, *resource.RepositoryInstructionsRequest) (*resource.RepositoryInstructionsPolicy, error) {
	c, err := skillconfig.Load(f.policies)
	if err != nil {
		return nil, err
	}
	out := resource.RepositoryInstructionsPolicy_builder{Enabled: proto.Bool(c.Repository.On(""))}
	for project, on := range c.Repository.Projects {
		out.Projects = append(out.Projects, resource.RepositoryInstructionsPolicy_Decision_builder{Project: projectid.Bytes(project), Enabled: &on}.Build())
	}
	return out.Build(), nil
}

func (f fixtureInstallation) SaveRepositoryInstructions(ctx context.Context, r *resource.SaveRepositoryInstructionsRequest) (*resource.RepositoryInstructionsPolicy, error) {
	var on *bool
	if r.HasEnabled() {
		on = proto.Bool(r.GetEnabled())
	}
	if _, err := skillconfig.SetRepository(f.policies, projectid.String(r.GetProject()), on); err != nil {
		return nil, err
	}
	return f.RepositoryInstructions(ctx, nil)
}

func (f fixtureInstallation) InspectRepository(_ context.Context, r *resource.InspectRepositoryRequest) (*resource.RepositoryContents, error) {
	c, err := skillconfig.Load(f.policies)
	if err != nil || !c.Repository.On(projectid.String(r.GetProject())) {
		return resource.RepositoryContents_builder{State: proto.String("off")}.Build(), err
	}
	item := func(kind, name, path, by, note string) *resource.RepositoryContents_Item {
		return resource.RepositoryContents_Item_builder{Kind: &kind, Name: &name, Path: &path, ShadowedBy: &by, Note: &note, Delivered: proto.Bool(by == "" && note == "")}.Build()
	}
	return resource.RepositoryContents_builder{State: proto.String("on"), Items: []*resource.RepositoryContents_Item{
		item("instructions", "CLAUDE.md", "CLAUDE.md", "", ""),
		item("skill", "review", ".claude/skills/review", "library", ""),
		item("agent", "scout", ".claude/agents/scout.md", "", "outside"),
	}}.Build(), nil
}
