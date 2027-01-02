package workspace

import (
	"context"
	"fmt"
	"os"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionpurge"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

// EraseSession destroys a session everywhere cxz keeps it. The project runtime
// goes first because the conversation is the part nothing can reconstruct; the
// manager's own leftovers are small and survive a re-run, so a failure between
// the two loses the journal and nothing else.
func (m *Manager) EraseSession(ctx context.Context, in *api.SessionEraseInput) (*api.SessionEraseReply, error) {
	r := sessionpurge.Request{Session: in.SessionId, DryRun: in.DryRun}
	project, err := m.projectOf(ctx, r.Session)
	if err != nil && in.ProjectId != "" {
		project, err = m.resolve(ctx, in.ProjectId)
	}
	if err != nil {
		return nil, err
	}
	if in.ProjectId != "" && !projectid.Same(in.ProjectId, project.ID) {
		return nil, fmt.Errorf("session belongs to another project")
	}
	lock := m.projectLock(project.ID)
	lock.Lock()
	defer lock.Unlock()
	conn, client, err := m.client(ctx, project)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if !r.DryRun && m.telemetryClient() != nil {
		if err = m.eraseTelemetry(ctx, project.ID, r.Session); err != nil {
			return nil, err
		}
	}
	listed := !r.DryRun
	if listed {
		m.erasing.Store(r.Session, true)
		defer m.erasing.Delete(r.Session)
		defer func() {
			if listed {
				m.relist(ctx, project.ID, client)
			}
		}()
	}
	reply, err := client.EraseSession(ctx, in)
	if err != nil {
		return nil, err
	}
	subject := sessionpurge.Subject{Session: r.Session, Project: project.ID, CreateID: in.CreateId}
	local := sessionpurge.Execute
	if r.DryRun {
		local = sessionpurge.Plan
	}
	here, err := local(ctx, sessionpurge.Manager, m.Root, subject)
	if err != nil {
		return nil, err
	}
	for _, t := range here.Targets {
		reply.Targets = append(reply.Targets, &api.SessionEraseTarget{
			Kind: t.Kind, Path: t.Path, Files: int32(t.Files), Bytes: t.Bytes,
		})
	}
	if !r.DryRun {
		m.skillsMu.Lock()
		err = skillconfig.ForgetSession(m.Root, r.Session)
		m.skillsMu.Unlock()
		if err != nil {
			return nil, err
		}
		m.writeMu.Lock()
		if m.removedSessions == nil {
			m.removedSessions = map[string]bool{}
		}
		m.removedSessions[r.Session] = true
		if err = m.writeTelemetryRegistry(project); err != nil {
			m.writeMu.Unlock()
			return nil, err
		}
		m.writeMu.Unlock()
		c, err := m.auxiliaryController()
		if err != nil {
			return nil, err
		}
		if err = c.Purge(r.Session); err != nil {
			return nil, err
		}
		kept := project.Sessions[:0]
		for _, s := range project.Sessions {
			if s.Id != r.Session {
				kept = append(kept, s)
			}
		}
		project.Sessions = kept
		if err = m.save(ctx, project); err != nil {
			return nil, err
		}
		listed = false
	}
	// Say what survives, so a caller reading the reply is not left to assume the
	// session was scrubbed out of places purge has no authority over.
	reply.Retained = []string{
		"project workspace files the agent wrote",
		"attachment bytes other sessions still reference",
		"manager and project logs that mention the session id",
	}
	return reply, nil
}

// relist takes a project's sessions from its runtime after an erase that
// failed, which may have been after the runtime let go of the session: it would
// read as one with nothing recorded until the next sweep. A runtime that does
// not answer leaves that to the sweep. The caller holds the project's lock.
func (m *Manager) relist(ctx context.Context, project string, client api.SessionsClient) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionSweepTimeout)
	defer cancel()
	list, err := client.List(ctx, &api.Empty{})
	if err != nil {
		return
	}
	p, err := m.resolve(ctx, project)
	if err != nil {
		return
	}
	for _, s := range list.Sessions {
		s.ProjectId = p.ID
	}
	p.Sessions = list.Sessions
	if err = m.save(ctx, p); err != nil {
		fmt.Fprintf(os.Stderr, "project %s: sessions after a failed erase: %v\n", p.ID, err)
	}
}

func (m *Manager) projectOf(ctx context.Context, session string) (*Project, error) {
	all, err := m.all(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		for _, s := range p.Sessions {
			if s.Id == session {
				return p, nil
			}
		}
	}
	return nil, errSessionNotFound
}
