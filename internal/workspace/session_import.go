package workspace

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Creating a session is the project runtime's, so an import goes down to it --
// the same hop a fork takes. Reading one does not, which is why only this half
// is here.
func (m *Manager) ImportSession(ctx context.Context, project, agent string, recv sessionarchive.Recv) (*api.Session, error) {
	if m.kube != nil {
		return nil, status.Error(codes.Unimplemented, "importing a session into a Kubernetes project is not implemented")
	}
	p, err := m.resolve(ctx, project)
	if err != nil {
		return nil, err
	}
	lock := m.projectLock(p.ID)
	lock.Lock()
	locked := true
	defer func() {
		if locked {
			lock.Unlock()
		}
	}()
	p, err = m.resolve(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	conn, _, err := m.client(ctx, p)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err = m.prepareAgent(ctx, p, agent); err != nil {
		return nil, err
	}
	// The transfer is the slow part and it is not a project transition; holding
	// the project while several hundred megabytes arrive would stop everything
	// else about it for as long as the link takes.
	lock.Unlock()
	locked = false
	client := resourceclient.New(conn)
	child, err := client.ImportSession(ctx, recv)
	if err != nil {
		return nil, err
	}
	// The session exists now, whether or not whoever asked for it is still
	// listening, so it is recorded either way.
	ctx = context.WithoutCancel(ctx)
	lock.Lock()
	defer lock.Unlock()
	return m.recordImported(ctx, p.ID, child, client)
}

// recordImported is what a fork does for its child: every later call finds a
// session's project in the project's own list, so one that is not there cannot
// be opened, exported or erased until a sweep happens to notice it.
func (m *Manager) recordImported(ctx context.Context, project string, child *api.Session, client api.SessionsClient) (*api.Session, error) {
	p, err := m.resolve(ctx, project)
	if err != nil {
		return nil, err
	}
	auxiliary, err := m.auxiliaryController()
	if err != nil {
		return nil, err
	}
	// A request made again answers the session it made the first time, which may
	// have been given another title since.
	if title, err := auxiliary.Title(child.Id); err != nil {
		return nil, err
	} else if title.Text != "" {
		child.Title = title.Text
	} else if child.Title != "" {
		if err = auxiliary.SetTitle(child.Id, child.Title); err != nil {
			return nil, err
		}
	}
	// An archive imported again after its session was erased gets the same
	// identity back, and is not one of the erased session's late frames.
	m.writeMu.Lock()
	delete(m.removedSessions, child.Id)
	m.writeMu.Unlock()
	list, err := client.List(ctx, &api.Empty{})
	if err != nil {
		return nil, err
	}
	p.Sessions = list.Sessions
	for _, item := range p.Sessions {
		item.ProjectId = p.ID
	}
	child.ProjectId = p.ID
	return child, m.save(ctx, p)
}
