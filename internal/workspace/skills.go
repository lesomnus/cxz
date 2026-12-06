package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

// syncSkills delivers only what this project's sessions are meant to see:
// every skill one of them may see, and the plan saying which session gets
// which. Resolving before the push is what keeps a library the installation
// shares from arriving everywhere: an unactivated skill costs the project
// nothing, not even the bytes.
func (m *Manager) syncSkills(ctx context.Context, client api.SessionsClient, project string) error {
	c, err := skillconfig.Load(m.Root)
	if err != nil {
		return err
	}
	bundle, err := filemap.Snapshot(m.Root, c.Mappings(m.Root, project))
	if err != nil {
		return err
	}
	b, err := json.Marshal(bundle)
	if err != nil {
		return err
	}
	plan, err := json.Marshal(c.Plan(project))
	if err != nil {
		return err
	}
	_, err = client.SyncSkills(ctx, &api.SyncSkillsInput{Bundle: b, Plan: plan})
	return err
}

// skillScope turns the handles a caller used into the scope the installation's
// settings are keyed by. A session is seen within its own project, whatever
// project the caller also named.
func (m *Manager) skillScope(ctx context.Context, project, session string) (skillconfig.Scope, error) {
	if session != "" {
		p, err := m.sessionProject(ctx, session)
		if err != nil {
			return skillconfig.Scope{}, err
		}
		return skillconfig.Scope{Project: p.ID, Session: session}, nil
	}
	id, err := m.projectScope(ctx, project)
	return skillconfig.Scope{Project: id}, err
}

func (m *Manager) GetSkills(ctx context.Context, r *api.SkillsInput) (*api.SkillsReply, error) {
	scope, err := m.skillScope(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	listing, err := skillconfig.List(m.Root, scope)
	if err != nil {
		return nil, err
	}
	return skillsReply(listing), nil
}

// AddSkill brings a skill in from the share directory on the manager's own
// filesystem. PutSkill is how a skill arrives from anywhere else.
func (m *Manager) AddSkill(ctx context.Context, r *api.SkillInput) (*api.SkillsReply, error) {
	return m.changeSkills(ctx, r.Project, "", func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.Add(m.Root, scope.Project, r.Name)
	})
}

func (m *Manager) PutSkill(ctx context.Context, r *api.SkillPutInput) (*api.SkillsReply, error) {
	files := make([]skillconfig.File, 0, len(r.Files))
	for _, f := range r.Files {
		files = append(files, skillconfig.File{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return m.changeSkills(ctx, r.Project, "", func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.Put(m.Root, scope.Project, r.Name, files)
	})
}

func (m *Manager) GetSkill(ctx context.Context, r *api.SkillGetInput) (*api.SkillFiles, error) {
	m.skillsMu.Lock()
	files, digest, err := skillconfig.Get(m.Root, r.Name)
	m.skillsMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := &api.SkillFiles{Name: r.Name, Digest: digest}
	for _, f := range files {
		out.Files = append(out.Files, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return out, nil
}

func (m *Manager) RemoveSkill(ctx context.Context, r *api.SkillInput) (*api.SkillsReply, error) {
	return m.changeSkills(ctx, r.Project, "", func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.Remove(m.Root, scope.Project, r.Name)
	})
}

func (m *Manager) SetSkillDefault(ctx context.Context, r *api.SkillDefaultInput) (*api.SkillsReply, error) {
	return m.changeSkills(ctx, "", "", func(skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.SetDefault(m.Root, r.Name, r.Enabled)
	})
}

func (m *Manager) SetProjectSkill(ctx context.Context, r *api.ProjectSkillInput) (*api.SkillsReply, error) {
	return m.changeSkills(ctx, r.Project, "", func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.SetProject(m.Root, scope.Project, r.Name, r.Enabled)
	})
}

func (m *Manager) ClearProjectSkill(ctx context.Context, r *api.ClearProjectSkillInput) (*api.SkillsReply, error) {
	return m.changeSkills(ctx, r.Project, "", func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.ClearProject(m.Root, scope.Project, r.Name)
	})
}

func (m *Manager) SetSessionSkill(ctx context.Context, r *api.SessionSkillInput) (*api.SkillsReply, error) {
	if r.Session == "" {
		return nil, fmt.Errorf("a session skill needs a session")
	}
	return m.changeSkills(ctx, "", r.Session, func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		return skillconfig.SetSession(m.Root, scope.Project, scope.Session, r.Name, r.Enabled)
	})
}

func (m *Manager) ClearSessionSkill(ctx context.Context, r *api.ClearSessionSkillInput) (*api.SkillsReply, error) {
	if r.Session == "" {
		return nil, fmt.Errorf("inherit needs a session to restore")
	}
	return m.changeSkills(ctx, "", r.Session, func(scope skillconfig.Scope) (skillconfig.Listing, error) {
		if _, err := skillconfig.ClearSession(m.Root, scope.Session, r.Name); err != nil {
			return skillconfig.Listing{}, err
		}
		// With its last decision gone the session is no longer recorded, so
		// its view is answered within the project it belongs to.
		return skillconfig.List(m.Root, scope)
	})
}

// SyncSkills is answered by a project container, not by a manager: the manager
// is the side that calls it.
func (m *Manager) SyncSkills(context.Context, *api.SyncSkillsInput) (*api.Receipt, error) {
	return nil, fmt.Errorf("skills are delivered to a project, not to a manager")
}

// changeSkills saves the change and then pushes it, because the change decides
// what a project may see; leaving it until something else happens to sync
// would mean a skill is switched on and not there. Changes are serialized: a
// put writes files and the index, and two at once would lose one.
func (m *Manager) changeSkills(ctx context.Context, project, session string, change func(skillconfig.Scope) (skillconfig.Listing, error)) (*api.SkillsReply, error) {
	scope, err := m.skillScope(ctx, project, session)
	if err != nil {
		return nil, err
	}
	m.skillsMu.Lock()
	listing, err := change(scope)
	m.skillsMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := skillsReply(listing)
	if failed := m.pushSkills(ctx, scope.Project); len(failed) > 0 {
		out.Message = strings.TrimSuffix(out.Message+"; ", "; ") +
			fmt.Sprintf("projects needing a retry: %s", strings.Join(failed, ", "))
	}
	return out, nil
}

// projectScope turns the handle a caller used into the project id the
// installation's settings are keyed by. An empty handle is the installation
// itself, and stays empty.
func (m *Manager) projectScope(ctx context.Context, handle string) (string, error) {
	if handle == "" {
		return "", nil
	}
	p, err := m.resolve(ctx, handle)
	if err != nil {
		return "", err
	}
	return p.ID, nil
}

func skillsReply(v skillconfig.Listing) *api.SkillsReply {
	out := &api.SkillsReply{Message: v.Message}
	for _, e := range v.Entries {
		out.Entries = append(out.Entries, &api.SkillEntry{
			Name: e.Name, Description: e.Description, Digest: e.Digest,
			Override: e.Override, SessionOverride: e.SessionOverride, Effective: e.Effective,
		})
	}
	return out
}

// pushSkills refreshes running projects, or just one when the change was
// scoped to it. Names that could not be reached are reported rather than
// failing the change, which is already saved. A project that is not running
// gets its skills when it next starts a session.
func (m *Manager) pushSkills(ctx context.Context, project string) []string {
	projects, err := m.all(ctx)
	if err != nil {
		return []string{err.Error()}
	}
	var failed []string
	for _, p := range projects {
		if p.ContainerID == "" || (project != "" && p.ID != project) {
			continue
		}
		if !m.projectRunning(ctx, p) {
			continue
		}
		conn, client, err := m.client(ctx, p)
		if err == nil {
			// A runtime older than the push is not a failure: it gets its
			// skills when it updates. Reaching it at all is another matter.
			if err = m.syncSkills(ctx, client, p.ID); unsupportedByRuntime(err) {
				err = nil
			}
			conn.Close()
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", p.Name, err))
		}
	}
	return failed
}

// projectRunning is whether a project's runtime is there to be told: its
// container on Docker, its pod on Kubernetes. It used to ask Docker even on
// Kubernetes, where every running project then counted as unreachable.
func (m *Manager) projectRunning(ctx context.Context, p *Project) bool {
	if m.kube != nil {
		pod, err := m.kubePod(ctx, p)
		return err == nil && pod != nil && pod.ready()
	}
	v, err := dockerx.Owned(ctx, p.ContainerID, m.Owner, p.storageID())
	return err == nil && v.State.Running
}
