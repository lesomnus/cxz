package workspace

import (
	"context"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (m *Manager) syncHistoryPolicy(ctx context.Context, client api.SessionsClient) error {
	_, err := m.pushHistoryPolicy(ctx, client)
	return err
}

// pushHistoryPolicy gives a project the installation's policy and answers with
// what the project says it now has, or nil when there is none to give.
func (m *Manager) pushHistoryPolicy(ctx context.Context, client api.SessionsClient) (*api.HistoryPolicy, error) {
	if _, err := os.Stat(filepath.Join(m.Root, "history-policy.json")); os.IsNotExist(err) {
		return nil, nil
	}
	p, err := historypolicy.Load(m.Root)
	if err != nil {
		return nil, err
	}
	return client.SetHistoryPolicy(ctx, historywire.FromPolicy(p))
}

func (m *Manager) GetHistoryPolicy(ctx context.Context, _ *api.Empty) (*api.HistoryPolicy, error) {
	p, err := historypolicy.Load(m.Root)
	if err != nil {
		return nil, err
	}
	return historywire.FromPolicy(p), nil
}

// SetHistoryPolicy saves the policy and pushes it to the projects that are
// running. The reply includes each project's delivery status.
func (m *Manager) SetHistoryPolicy(ctx context.Context, in *api.HistoryPolicy) (*api.HistoryPolicy, error) {
	if err := historywire.Save(m.Root, in); err != nil {
		return nil, err
	}
	projects, err := m.all(ctx)
	if err != nil {
		return nil, err
	}
	var targets []*api.RetentionTarget
	for _, p := range projects {
		reply, running, err := m.projectHistoryPolicy(ctx, p)
		targets = append(targets, historyTarget(p.Name, reply, running, err))
	}
	out, err := m.GetHistoryPolicy(ctx, &api.Empty{})
	if err == nil {
		out.Targets = targets
	}
	return out, err
}

func (m *Manager) projectHistoryPolicy(ctx context.Context, p *Project) (reply *api.HistoryPolicy, running bool, err error) {
	if p.ContainerID == "" {
		return nil, false, nil
	}
	v, err := dockerx.Owned(ctx, p.ContainerID, m.Owner, p.ID)
	if err != nil {
		return nil, true, err
	}
	if !v.State.Running {
		return nil, false, nil
	}
	conn, client, err := m.client(ctx, p)
	if err != nil {
		return nil, true, err
	}
	defer conn.Close()
	reply, err = m.pushHistoryPolicy(ctx, client)
	return reply, true, err
}

func historyTarget(name string, reply *api.HistoryPolicy, running bool, err error) *api.RetentionTarget {
	t := &api.RetentionTarget{Project: name, State: "applied"}
	switch {
	case err != nil:
		t.State, t.Message = "failed", err.Error()
	case !running:
		t.State = "pending"
	case len(reply.GetEffective()) == 0:
		t.State, t.Message = "failed", "runtime did not confirm the effective limits"
	}
	return t
}

// A project runtime older than the manager routes an action it does not know
// to the manager path it never has, and answers with that failed precondition;
// one older still does not serve the call at all.
func unsupportedByRuntime(err error) bool {
	switch status.Code(err) {
	case codes.FailedPrecondition, codes.Unimplemented:
		return true
	}
	return false
}

// Deliver the skill plan before starting an agent. A failed delivery must not
// start a session with stale decisions.
func (m *Manager) syncRuntimePreferences(ctx context.Context, client api.SessionsClient, project string) error {
	for _, push := range []func() error{
		func() error { return m.syncFileMappings(ctx, client) },
		func() error { return m.syncHistoryPolicy(ctx, client) },
		func() error { return m.syncMCP(ctx, client, project) },
	} {
		if err := push(); err != nil && !unsupportedByRuntime(err) {
			return err
		}
	}
	return m.syncSkills(ctx, client, project)
}

// GetHistoryFloor is answered by the project runtime that holds the session, so
// a manager asks the one that does. It is on the resource API because that is
// what the connection to a project container speaks -- I had this wrong in
// #139, where it was called runtime-only and the one caller was left on the
// Docker envelope, which by then no longer carried it.
func (m *Manager) GetHistoryFloor(ctx context.Context, r *api.SessionRef) (*api.HistoryFloorReply, error) {
	conn, client, err := m.ClientFor(ctx, r.Id)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return client.GetHistoryFloor(ctx, r)
}
