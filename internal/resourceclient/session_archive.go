package resourceclient

import (
	"context"
	"errors"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/resource"
)

// Session is one session as the server has it, with its project and account.
func (c *Client) Session(ctx context.Context, session string) (*resource.Session, error) {
	return c.sessions.Get(ctx, resource.SessionGetRequest_builder{Ref: sr(session), Select: resource.SessionSelect_builder{
		All: ptr(true), Project: resource.ProjectSelect_builder{All: ptr(true)}.Build(), Account: resource.AccountSelect_builder{All: ptr(true)}.Build(),
	}.Build()}.Build())
}

// MoveSession is one of the steps of a move; see SessionMoveRequest.
func (c *Client) MoveSession(ctx context.Context, r *resource.SessionMoveRequest) (*resource.Session, error) {
	return c.sessions.Move(ctx, r)
}

// ArrivingFrom are the sessions here that hold a copy of another installation's
// session and were not released.
func (c *Client) ArrivingFrom(ctx context.Context, installation, session string) (ids []string, err error) {
	for after := ""; ; {
		page, err := c.sessions.List(ctx, resource.SessionListRequest_builder{Size: 200, After: after}.Build())
		if err != nil {
			return nil, err
		}
		for _, v := range page.GetItems() {
			if m := v.GetMove(); m.GetState() == "arriving" && m.GetSession() == session && m.GetInstallation() == installation {
				ids = append(ids, v.GetRuntimeId())
			}
		}
		if after = page.GetNext(); after == "" {
			return ids, nil
		}
	}
}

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
