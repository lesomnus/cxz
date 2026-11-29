package workspace

import (
	"context"
	"fmt"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionarchive"
)

// Creating a session is the project runtime's, so an import goes down to it --
// the same hop a fork takes. Reading one does not, which is why only this half
// is here.
func (m *Manager) ImportSession(ctx context.Context, project string, recv sessionarchive.Recv) (*api.Session, error) {
	if m.kube != nil {
		return nil, fmt.Errorf("importing a session into a Kubernetes project is not implemented")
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
	if err = m.prepareAgent(ctx, p, "claude"); err != nil {
		return nil, err
	}
	// The transfer is the slow part and it is not a project transition; holding
	// the project while several hundred megabytes arrive would stop everything
	// else about it for as long as the link takes.
	lock.Unlock()
	locked = false
	return resourceclient.New(conn).ImportSession(ctx, recv)
}
