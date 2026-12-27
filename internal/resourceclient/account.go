package resourceclient

import (
	"context"
	"fmt"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func ar(alias string) *resource.AccountRef {
	if alias == "" {
		return nil
	}
	return resource.AccountRef_builder{Alias: &alias}.Build()
}
func (c *Client) Account(ctx context.Context, alias string) (*resource.Account, error) {
	return c.Accounts.Get(ctx, resource.AccountGetRequest_builder{Ref: ar(alias), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
}

// EnsureAccount mirrors only selected metadata into the project resource DB.
func (c *Client) EnsureAccount(ctx context.Context, alias, agent string, selected ...string) error {
	backend := ""
	if len(selected) > 0 {
		backend = selected[0]
	}
	b, e := accounts.Select(agent, backend)
	if e != nil {
		return e
	}
	backend = b.Info().ID
	a, err := c.Account(ctx, alias)
	if status.Code(err) == codes.NotFound {
		a, err = c.Accounts.Add(ctx, resource.AccountAddRequest_builder{Alias: alias, Name: alias, Agent: agent, AuthBackend: backend}.Build())
		if status.Code(err) == codes.AlreadyExists {
			a, err = c.Account(ctx, alias)
		}
		if status.Code(err) == codes.InvalidArgument && agent == string(accounts.Claude) && backend == accounts.BrokeredAccessToken {
			return errOldRuntime
		}
	}
	if err != nil {
		return err
	}
	if len(selected) == 0 || selected[0] == "" {
		// What was not asked for changes nothing of an account that is there.
		backend = a.GetAuthBackend()
	}
	return followLogin(ctx, c.Accounts, a, agent, backend)
}

// errOldRuntime is a project whose cxz knows a Claude account only by the login
// of each session.
var errOldRuntime = status.Error(codes.FailedPrecondition, "this project runs a cxz that knows no login kept for a Claude account; restart the project to update it")

// followLogin makes what a project has of an account log in the way the account
// does now.
func followLogin(ctx context.Context, srv resource.AccountServiceClient, a *resource.Account, agent, backend string, opts ...grpc.CallOption) error {
	if a.GetAgent() == agent && (a.GetAuthBackend() == backend || backend == "") {
		return nil
	}
	if !accounts.SameAccount(a.GetAgent(), a.GetAuthBackend(), agent, backend) {
		return fmt.Errorf("account agent mismatch")
	}
	now, err := srv.Patch(ctx, resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), AuthBackend: &backend, DateUpdated: a.GetDateUpdated()}.Build(), opts...)
	if err != nil {
		return err
	}
	if now.GetAuthBackend() != backend {
		return errOldRuntime
	}
	return nil
}
func br(id string) *resource.AuthBindingRef {
	return resource.AuthBindingRef_builder{BindingId: &id}.Build()
}
func (c *Client) Bind(ctx context.Context, project, account string) (*resource.AuthBinding, error) {
	return c.Bindings.Add(ctx, resource.AuthBindingAddRequest_builder{Project: pr(project), Account: ar(account)}.Build())
}
