package resourceclient

import (
	"context"
	"errors"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/sessionarchive"
)

// The Manager relays an archive to the project runtime over the same RPC the
// client used to send it, as a session login is relayed: the runtime serves the
// resource layer too, so there is one definition of the stream rather than an
// internal copy of it, and the runtime resolves the placement out of its own
// replica rather than being handed one to trust.
func (c *Client) ImportSession(ctx context.Context, recv sessionarchive.Recv) (*api.Session, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.sessions.Import(ctx)
	if err != nil {
		return nil, err
	}
	for {
		frame, err := recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if err = stream.Send(frame); err != nil {
			return nil, err
		}
	}
	child, err := stream.CloseAndRecv()
	if err != nil {
		return nil, err
	}
	return c.view(ctx, child)
}
