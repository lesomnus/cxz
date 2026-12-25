package workspace

import (
	"context"
	"errors"
	"fmt"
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
// running. What became of it in each is answered with it. A client that does not
// read that is given an error instead, so that a project left on the old limits
// is not taken for one that has the new ones.
func (m *Manager) SetHistoryPolicy(ctx context.Context, in *api.HistoryPolicy) (*api.HistoryPolicy, error) {
	stored, err := historypolicy.Load(m.Root)
	if err != nil && in.Records == nil {
		return nil, err
	}
	if err = historypolicy.Save(m.Root, historywire.ToPolicy(in, stored)); err != nil {
		return nil, err
	}
	projects, err := m.all(ctx)
	if err != nil {
		return nil, err
	}
	var targets []*api.RetentionTarget
	var failures []error
	for _, p := range projects {
		reply, running, err := m.projectHistoryPolicy(ctx, p)
		t := historyTarget(p.Name, reply, running, err)
		targets = append(targets, t)
		if t.State == "failed" {
			failures = append(failures, fmt.Errorf("%s: %w", p.Name, err))
		}
	}
	if err := errors.Join(failures...); err != nil && in.Records == nil {
		return nil, fmt.Errorf("history policy saved; some projects require a retry: %w", err)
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
	v, err := dockerx.Owned(ctx, p.ContainerID, m.Owner, p.storageID())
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

// historyTarget is what a push came to. A runtime from before categories takes
// the budgets it knows and answers with only those.
func historyTarget(name string, reply *api.HistoryPolicy, running bool, err error) *api.RetentionTarget {
	t := &api.RetentionTarget{Project: name, State: "applied"}
	switch {
	case err != nil:
		t.State, t.Message = "failed", err.Error()
	case !running:
		t.State = "pending"
	case len(reply.GetEffective()) == 0:
		t.State = "outdated"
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

// Every preference here lands at the next agent start rather than in the
// running container, so a runtime that cannot take one must not decide whether
// the project can be used. Refusing took the whole project down -- no resume,
// no new session -- and project runtimes only update once their sessions fall
// quiet, which a stopped session waiting to be resumed cannot bring about.
func (m *Manager) syncRuntimePreferences(ctx context.Context, client api.SessionsClient, project string) error {
	for _, push := range []func() error{
		func() error { return m.syncFileMappings(ctx, client) },
		func() error { return m.syncHistoryPolicy(ctx, client) },
		func() error { return m.syncMCP(ctx, client, project) },
		func() error { return m.syncSkills(ctx, client, project) },
	} {
		if err := push(); err != nil && !unsupportedByRuntime(err) {
			return err
		}
	}
	return nil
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
