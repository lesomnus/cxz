package resourceclient

import (
	"context"
	"errors"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/sessionarchive"
)

// ExportSession hands each frame to the sink as it arrives.
func (c *Client) ExportSession(ctx context.Context, session string, send sessionarchive.Sink) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.sessions.Export(ctx, sr(session))
	if err != nil {
		return err
	}
	for {
		frame, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = send(frame); err != nil {
			return err
		}
	}
}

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
		if err = stream.Send(frame); errors.Is(err, io.EOF) {
			// The far side has already answered. What it said is the reason, and
			// is read below; this error only says that there is one.
			break
		} else if err != nil {
			return nil, err
		}
	}
	child, err := stream.CloseAndRecv()
	if err != nil {
		return nil, err
	}
	return c.view(ctx, child)
}
