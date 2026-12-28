package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/projectspec"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (m *Manager) connectAccount(ctx context.Context, p *Project, account, agent, backend string) error {
	if backend != accounts.BrokeredAccessToken {
		return nil
	}
	scope := p.ID
	if b, err := m.readRuntime(ctx, p); err != nil {
		return err
	} else if len(b) > 0 {
		var r Runtime
		if err = json.Unmarshal(b, &r); err != nil {
			return err
		}
		if !projectid.Same(r.ProjectID, p.ID) {
			return fmt.Errorf("runtime project identity mismatch")
		}
		scope = r.ProjectID
	}
	grant, err := accounts.IssueGrant(m.Root, agent, scope, account)
	if err != nil {
		return accounts.CentralLoginError(err, agent)
	}
	raw, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	cmd := m.containerCommand(ctx, "-i", "--user", p.RemoteUser, p.ContainerID, "/cxz/tools/cxz", "--state", projectspec.StateDir, "_account-bind")
	cmd.Stdin = bytes.NewReader(raw)
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("could not connect central account to project")
	}
	return nil
}

func (m *Manager) ResumeSession(ctx context.Context, r *api.Control) (*api.Session, error) {
	ctx, _, end, err := m.begin(ctx, sessionLimit)
	if err != nil {
		return nil, err
	}
	defer end()
	all, err := m.all(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		for _, s := range p.Sessions {
			if s.Id != r.SessionId {
				continue
			}
			// Resuming is asking for the project. This session is among those
			// a wake resumes, if it was running.
			if err = m.kubeWake(ctx, p); err != nil {
				return nil, err
			}
			lock := m.projectLock(p.ID)
			lock.Lock()
			defer lock.Unlock()
			p, err = m.resolve(ctx, p.ID)
			if err != nil {
				return nil, err
			}
			out, err := m.resumeSession(ctx, p, r)
			if err == nil && p.resumed(r.SessionId) {
				err = m.save(ctx, p)
			}
			return out, err
		}
	}
	return nil, status.Error(codes.NotFound, "session not found")
}

// resumeSession is ResumeSession's work, under the project's lock.
func (m *Manager) resumeSession(ctx context.Context, p *Project, r *api.Control) (*api.Session, error) {
	conn, client, err := m.client(ctx, p)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	v, err := client.Get(ctx, &api.SessionRef{Id: r.SessionId})
	if err != nil {
		return nil, fmt.Errorf("resume: read project runtime session: %w", err)
	}
	if liveSession(v) {
		return v, nil
	}
	if v.RunId != r.RunId {
		return nil, status.Error(codes.FailedPrecondition, "stale run_id")
	}
	if err = m.connectAccount(ctx, p, v.Account, v.Agent, v.AuthBackend); err != nil {
		return nil, err
	}
	if err = m.syncRuntimePreferences(ctx, client, p.ID); err != nil {
		return nil, fmt.Errorf("resume: sync project runtime preferences: %w", err)
	}
	out, err := client.Resume(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("resume: project runtime Resume RPC: %w", err)
	}
	return out, nil
}
func liveSession(s *api.Session) bool {
	return s.State == "starting" || s.State == "idle" || s.State == "working" || s.State == "waiting_input"
}
