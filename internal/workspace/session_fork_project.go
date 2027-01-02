package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// forkInto makes the child in another project than its source's. A project's
// runtime has its own state and nobody else's, so the one the child belongs to
// makes it, out of an archive the source's runtime writes. Both are asked over
// the network, and so a pod is as good as a container.
//
// Writing an archive does not hold the session still, as a fork beside the
// source does. So the source must not run, and its project is locked for the
// copy, which is what keeps it from being started. No two projects are locked at
// once: two forks that cross would wait for each other.
func (m *Manager) forkInto(ctx context.Context, from *Project, r *api.SessionForkInput) (*api.Session, error) {
	to, err := m.resolve(ctx, r.ProjectId)
	if err != nil {
		return nil, err
	}
	source, sourceConn, err := m.forkClient(ctx, from)
	if err != nil {
		return nil, err
	}
	defer sourceConn.Close()
	target, targetConn, err := m.forkClient(ctx, to)
	if err != nil {
		return nil, err
	}
	defer targetConn.Close()

	child, err := forkable(ctx, source, target, r)
	if err != nil {
		return nil, err
	}
	if child == nil {
		if err = m.prepareForkAgent(ctx, to, r.Agent); err != nil {
			return nil, err
		}
		if child, err = m.copyInto(ctx, from, source, target, r); err != nil {
			return nil, err
		}
	}

	// The child exists from here on, so it is recorded even for a caller who
	// has stopped listening.
	ctx = context.WithoutCancel(ctx)
	lock := m.projectLock(to.ID)
	lock.Lock()
	defer lock.Unlock()
	auxiliary, err := m.auxiliaryController()
	if err != nil {
		return nil, err
	}
	// None until the child was recorded once. An earlier request may have got as
	// far as making it, and then this one finishes what that began.
	recorded, err := auxiliary.Title(child.Id)
	if err != nil {
		return nil, err
	}
	if err = auxiliary.InheritSession(r.SessionId, child.Id); err != nil {
		return nil, err
	}
	if recorded.Text == "" && r.Title != "" {
		if err = auxiliary.SetTitle(child.Id, r.Title); err != nil {
			return nil, err
		}
	}
	return m.recordImported(ctx, to.ID, child, target)
}

// forkClient is a client of one of the two projects, whose failure says which.
func (m *Manager) forkClient(ctx context.Context, p *Project) (*resourceclient.Client, *grpc.ClientConn, error) {
	conn, _, err := m.client(ctx, p)
	if err != nil {
		var absent *runtimeAbsentError
		if errors.As(err, &absent) || status.Code(err) == codes.FailedPrecondition {
			err = &Precondition{Message: fmt.Sprintf("a fork into another project needs both running: %s: %v", p.Name, status.Convert(err).Message())}
		}
		return nil, nil, err
	}
	return resourceclient.New(conn), conn, nil
}

func (m *Manager) prepareForkAgent(ctx context.Context, p *Project, agent string) error {
	lock := m.projectLock(p.ID)
	lock.Lock()
	defer lock.Unlock()
	p, err := m.resolve(ctx, p.ID)
	if err != nil {
		return err
	}
	if err = m.prepareAgent(ctx, p, agent); err != nil && ctx.Err() == nil {
		return &Precondition{Message: fmt.Sprintf("project %s cannot run the conversation: %v", p.Name, err)}
	}
	return err
}

// copyInto has the target's runtime make the child, unless another request with
// the same client id was first.
func (m *Manager) copyInto(ctx context.Context, from *Project, source, target *resourceclient.Client, r *api.SessionForkInput) (*api.Session, error) {
	lock := m.projectLock(from.ID)
	lock.Lock()
	defer lock.Unlock()
	if child, err := forkable(ctx, source, target, r); child != nil || err != nil {
		return child, err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, sessionfork.Deadline, fmt.Errorf("the fork did not finish within %s", sessionfork.Deadline))
	defer cancel()
	child, err := target.ImportSession(ctx, forkFrames(ctx, source, r))
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = status.Error(codes.DeadlineExceeded, context.Cause(ctx).Error())
	}
	return child, err
}

// forkable answers the child an earlier request made, or that there is none and
// the source can be forked.
func forkable(ctx context.Context, source, target *resourceclient.Client, r *api.SessionForkInput) (*api.Session, error) {
	child, err := target.Get(ctx, &api.SessionRef{Id: sessionarchive.ChildID(r.SessionId, r.ClientId)})
	if err == nil {
		// Asked for before the source is looked at, which may have gone on since.
		run, err := forkedRun(ctx, target, child.Id)
		if err != nil {
			return nil, err
		}
		if run != "" && run != r.RunId {
			return nil, status.Error(codes.AlreadyExists, "client_id reused")
		}
		return child, nil
	}
	if status.Code(err) != codes.NotFound {
		return nil, err
	}
	v, err := source.Get(ctx, &api.SessionRef{Id: r.SessionId})
	if err != nil {
		return nil, err
	}
	if v.RunId != r.RunId {
		return nil, status.Error(codes.FailedPrecondition, "stale run_id")
	}
	switch v.State {
	case "stopped", "interrupted", "failed":
		return nil, nil
	}
	return nil, status.Error(codes.FailedPrecondition, "stop the session before forking it into another project")
}

// forkedRun is the run a fork was taken of, from the boundary in its history.
// What it took from a source that was itself a fork has one too, so the last
// one is its own.
func forkedRun(ctx context.Context, c *resourceclient.Client, id string) (run string, err error) {
	for after := uint64(0); ; {
		page, err := c.History(ctx, &api.WatchRequest{SessionId: id, AfterSeq: after, Limit: 1000})
		if err != nil {
			return "", err
		}
		if len(page.Events) == 0 {
			return run, nil
		}
		for _, e := range page.Events {
			if after = e.Seq; e.Kind == core.ForkBoundaryKind {
				var origin core.ForkOrigin
				if err = json.Unmarshal(e.Payload, &origin); err != nil {
					return "", err
				}
				run = origin.RunID
			}
		}
	}
}

// forkFrames is the source's archive, placed in the other project on the account
// that was asked for. That account is said as the Manager knows it, for a runtime
// that has never run it, and without a pin: see relayImport.
func forkFrames(ctx context.Context, source *resourceclient.Client, r *api.SessionForkInput) sessionarchive.Recv {
	frames, failed := make(chan *resource.Archive), make(chan error, 1)
	go func() {
		err := source.ExportSession(ctx, r.SessionId, func(f *resource.Archive) error {
			select {
			case frames <- f:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if err == nil {
			err = io.EOF
		}
		failed <- err
	}()
	exported := sessionarchive.Verified(func() (*resource.Archive, error) {
		select {
		case f := <-frames:
			return f, nil
		case err := <-failed:
			return nil, err
		}
	})
	next := []*resource.Archive{resource.Archive_builder{Target: resource.ArchiveTarget_builder{
		Project: projectid.Ref(r.ProjectId), Account: resource.AccountRef_builder{Alias: &r.Account}.Build(), ClientId: &r.ClientId, Name: &r.Title,
	}.Build()}.Build()}
	return sessionarchive.Sealed(func() (*resource.Archive, error) {
		for {
			if len(next) > 0 {
				f := next[0]
				next = next[1:]
				return f, nil
			}
			f, err := exported()
			if err != nil {
				return nil, err
			}
			switch f.WhichPart() {
			case resource.Archive_Account_case:
				continue
			case resource.Archive_Header_case:
				next = append(next, resource.Archive_builder{Account: resource.ArchiveAccount_builder{
					Alias: &r.Account, Agent: &r.Agent, AuthBackend: &r.AuthBackend,
				}.Build()}.Build())
			}
			return f, nil
		}
	})
}
