package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ensureAccount makes an account exist on the far side before an operation
// names it there.
//
// A project runtime learns its accounts from the sessions it is given: the
// projection registers one when a session manifest names it. So every account
// a session has ever run on is there, and an account none has is not --
// including the one a session is being moved onto, which is named before any
// manifest there names it. The far side then answers "Account not found" for an
// account that exists perfectly well where the request came from.
//
// This is the same problem an archive solves by carrying its account, and the
// same answer: the side that knows sends what the other needs in order to
// agree. Nothing secret crosses -- an alias, an agent and a login shape. The
// credential stays where it was.
func (c *Client) ensureAccount(ctx context.Context, alias, agent, backend string, opts ...grpc.CallOption) error {
	if alias == "" || agent == "" {
		// Without the agent there is nothing to create an account from, and
		// without an alias there is no account in the request at all. Both are
		// the old shape of this call; let the far side answer as it used to.
		return nil
	}
	a, err := c.accounts.Get(ctx, resource.AccountGetRequest_builder{Ref: ar(alias), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build(), opts...)
	if err == nil {
		return followLogin(ctx, c.accounts, a, agent, backend, opts...)
	}
	if status.Code(err) != codes.NotFound {
		return err
	}
	_, err = c.accounts.Add(ctx, resource.AccountAddRequest_builder{
		Alias: alias, Name: alias, Agent: agent, AuthBackend: backend,
	}.Build(), opts...)
	if status.Code(err) == codes.AlreadyExists {
		// Another relay got there first, which is the outcome either way.
		return nil
	}
	return err
}
