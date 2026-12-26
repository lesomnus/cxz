package workspace

import (
	"context"
	"sort"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func repositoryInstructions(r skillconfig.Repository) *api.RepositoryInstructions {
	out := &api.RepositoryInstructions{Enabled: r.On("")}
	for project, on := range r.Projects {
		out.Projects = append(out.Projects, &api.RepositoryDecision{Project: project, Enabled: on})
	}
	sort.Slice(out.Projects, func(i, j int) bool { return out.Projects[i].Project < out.Projects[j].Project })
	return out
}

func (m *Manager) GetRepositoryInstructions(context.Context, *api.Empty) (*api.RepositoryInstructions, error) {
	m.skillsMu.Lock()
	c, err := skillconfig.Load(m.Root)
	m.skillsMu.Unlock()
	if err != nil {
		return nil, err
	}
	return repositoryInstructions(c.Repository), nil
}

// SetRepositoryInstructions reaches the projects as a skill's activation does.
func (m *Manager) SetRepositoryInstructions(ctx context.Context, r *api.RepositoryInstructionsInput) (*api.RepositoryInstructions, error) {
	project, err := m.projectScope(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	if project == "" && r.Enabled == nil {
		return nil, status.Error(codes.InvalidArgument, "the default is on or off; only a project inherits")
	}
	out, err := changeSkill(m, ctx, project, func() (skillconfig.Repository, error) {
		return skillconfig.SetRepository(m.Root, project, r.Enabled)
	})
	if err != nil {
		return nil, err
	}
	return repositoryInstructions(out), nil
}

// InspectRepository asks the project's runtime, which is where the workspace
// is and what reads it for a session.
func (m *Manager) InspectRepository(ctx context.Context, r *api.SkillsInput) (*api.RepositoryContents, error) {
	unavailable := &api.RepositoryContents{State: "unavailable"}
	var p *Project
	var err error
	switch {
	case r.Session != "":
		p, err = m.sessionProject(ctx, r.Session)
	case r.Project != "":
		p, err = m.resolve(ctx, r.Project)
	default:
		return nil, status.Error(codes.InvalidArgument, "a repository is a project's or a session's: name one")
	}
	if err != nil {
		return nil, err
	}
	if p.ContainerID == "" || !m.projectRunning(ctx, p) {
		return unavailable, nil
	}
	conn, client, err := m.client(ctx, p)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	out, err := client.InspectRepository(ctx, &api.SkillsInput{Session: r.Session})
	if unsupportedByRuntime(err) {
		return unavailable, nil
	}
	return out, err
}
