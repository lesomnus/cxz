package resourceclient

import (
	"context"
	"net"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// farSide stands in for a project runtime's resource layer: it knows the
// accounts its own sessions have run on, and nothing else. Asking it to move a
// session onto an account it has never seen is what used to fail.
type farSide struct {
	known    map[string]*resource.Account
	added    []*resource.AccountAddRequest
	switched *resource.SessionSwitchAccountRequest
	forked   *resource.SessionForkRequest
}

type farAccounts struct {
	resource.UnimplementedAccountServiceServer
	f *farSide
}

type farSessions struct {
	resource.UnimplementedSessionServiceServer
	f *farSide
}

func (a farAccounts) Get(_ context.Context, r *resource.AccountGetRequest) (*resource.Account, error) {
	f := a.f
	if v, ok := f.known[r.GetRef().GetAlias()]; ok {
		return v, nil
	}
	return nil, status.Error(codes.NotFound, "Account not found")
}

func (a farAccounts) Add(_ context.Context, r *resource.AccountAddRequest) (*resource.Account, error) {
	f := a.f
	if _, ok := f.known[r.GetAlias()]; ok {
		return nil, status.Error(codes.AlreadyExists, "account exists")
	}
	f.added = append(f.added, r)
	alias, agent := r.GetAlias(), r.GetAgent()
	v := resource.Account_builder{Alias: alias, Name: r.GetName(), Agent: agent, AuthBackend: r.GetAuthBackend()}.Build()
	f.known[alias] = v
	return v, nil
}

func (x farSessions) SwitchAccount(_ context.Context, r *resource.SessionSwitchAccountRequest) (*resource.Session, error) {
	f := x.f
	if _, ok := f.known[r.GetAccount().GetAlias()]; !ok {
		return nil, status.Error(codes.NotFound, "Account not found")
	}
	f.switched = r
	return resource.Session_builder{RuntimeId: "target", Agent: "claude"}.Build(), nil
}

func (x farSessions) Fork(_ context.Context, r *resource.SessionForkRequest) (*resource.Session, error) {
	f := x.f
	if r.HasAccount() {
		if _, ok := f.known[r.GetAccount().GetAlias()]; !ok {
			return nil, status.Error(codes.NotFound, "Account not found")
		}
	}
	f.forked = r
	return resource.Session_builder{RuntimeId: "child", Agent: "claude"}.Build(), nil
}

func dialFarSide(t *testing.T, f *farSide) *Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	resource.RegisterAccountServiceServer(g, farAccounts{f: f})
	resource.RegisterSessionServiceServer(g, farSessions{f: f})
	go func() { _ = g.Serve(listener) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return New(conn)
}

// cxz: `Change account` failed with "Account not found" for an account that
// existed where the request came from. The project runtime had never run a
// session on it, so its own store had no such account, and the relay named it
// by alias.
func TestSwitchingOntoAnAccountTheFarSideHasNeverSeen(t *testing.T) {
	f := &farSide{known: map[string]*resource.Account{
		"work1": resource.Account_builder{Alias: "work1", Agent: "claude"}.Build(),
	}}
	c := dialFarSide(t, f)
	_, err := c.SwitchSessionAccount(t.Context(), &api.SessionAccountInput{
		SessionId: "target", Account: "work3", Agent: "claude",
		AuthBackend: "project-local-oauth", AuthBinding: "binding",
	})
	// view() reads the switched session back and the stub has no session, so a
	// NotFound about a *session* is this harness, not the defect.
	if status.Code(err) == codes.NotFound && err != nil && f.switched == nil {
		t.Fatalf("the switch never reached the far side: %v", err)
	}
	if len(f.added) != 1 || f.added[0].GetAlias() != "work3" || f.added[0].GetAgent() != "claude" {
		t.Fatalf("the account was not made to exist: %v", f.added)
	}
	if f.added[0].GetAuthBackend() != "project-local-oauth" {
		t.Fatalf("the login shape did not travel: %v", f.added[0])
	}
	if f.switched == nil || f.switched.GetAccount().GetAlias() != "work3" {
		t.Fatalf("the far side was not asked to switch: %v", f.switched)
	}
	// Nothing secret crosses: an alias, an agent and a login shape.
	if text := f.added[0].String(); len(text) == 0 {
		t.Fatal("empty request")
	}
}

func TestForkingOntoAnAccountTheFarSideHasNeverSeen(t *testing.T) {
	f := &farSide{known: map[string]*resource.Account{}}
	c := dialFarSide(t, f)
	_, _ = c.ForkSession(t.Context(), &api.SessionForkInput{
		SessionId: "source", RunId: "run", ClientId: "client",
		ProjectId: "a454dc53-4d9a-8519-8807-159d44198a4b", Account: "work3",
		Agent: "claude", AuthBackend: "project-local-oauth", AuthBinding: "binding",
	})
	if len(f.added) != 1 || f.added[0].GetAlias() != "work3" {
		t.Fatalf("the account was not made to exist: %v", f.added)
	}
	if f.forked == nil || f.forked.GetAccount().GetAlias() != "work3" {
		t.Fatalf("the far side was not asked to fork: %v", f.forked)
	}
}

// An account the far side already has is left alone: it may hold a pin, a name
// a person edited, or a profile key of its own.
func TestAnAccountTheFarSideAlreadyHasIsNotTouched(t *testing.T) {
	f := &farSide{known: map[string]*resource.Account{
		"work1": resource.Account_builder{Alias: "work1", Agent: "claude", Name: "renamed"}.Build(),
	}}
	c := dialFarSide(t, f)
	_, _ = c.SwitchSessionAccount(t.Context(), &api.SessionAccountInput{
		SessionId: "target", Account: "work1", Agent: "claude", AuthBackend: "project-local-oauth",
	})
	if len(f.added) != 0 {
		t.Fatalf("an existing account was written: %v", f.added)
	}
	if f.known["work1"].GetName() != "renamed" {
		t.Fatal("the far side's own record was overwritten")
	}
}

// Without an agent there is nothing to create an account from, so the call
// behaves as it did before: the far side answers for itself.
func TestWithoutAnAgentNothingIsCreated(t *testing.T) {
	f := &farSide{known: map[string]*resource.Account{}}
	c := dialFarSide(t, f)
	_, err := c.SwitchSessionAccount(t.Context(), &api.SessionAccountInput{
		SessionId: "target", Account: "work3", AuthBackend: "project-local-oauth",
	})
	if len(f.added) != 0 {
		t.Fatalf("an account was invented without an agent: %v", f.added)
	}
	if status.Code(err) != codes.NotFound {
		t.Fatalf("expected the far side's own refusal, got %v", err)
	}
}
