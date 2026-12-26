package resourceclient

import (
	"context"
	"errors"
	"github.com/lesomnus/cxz/internal/projectid"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type preflightProjects struct {
	resource.ProjectServiceClient
	items  []*resource.Project
	writes int
	// What Check answers.
	refusal error
}

func (p *preflightProjects) List(context.Context, *resource.ProjectListRequest, ...grpc.CallOption) (*resource.ProjectListResponse, error) {
	return resource.ProjectListResponse_builder{Items: p.items}.Build(), nil
}
func (p *preflightProjects) Add(context.Context, *resource.ProjectAddRequest, ...grpc.CallOption) (*resource.Project, error) {
	p.writes++
	return p.items[0], nil
}
func (p *preflightProjects) Get(context.Context, *resource.ProjectGetRequest, ...grpc.CallOption) (*resource.Project, error) {
	return p.items[0], nil
}
func (p *preflightProjects) Start(context.Context, *resource.ProjectStartRequest, ...grpc.CallOption) (*resource.Project, error) {
	p.writes++
	return p.items[0], nil
}
func (p *preflightProjects) Check(context.Context, *resource.ProjectStartRequest, ...grpc.CallOption) (*resource.ProjectCheckReply, error) {
	return &resource.ProjectCheckReply{}, p.refusal
}
func (p *preflightProjects) Remove(context.Context, *resource.ProjectControl, ...grpc.CallOption) (*resource.Project, error) {
	p.writes++
	return p.items[0], nil
}

type preflightAccounts struct{ resource.AccountServiceClient }

func (preflightAccounts) Get(_ context.Context, r *resource.AccountGetRequest, _ ...grpc.CallOption) (*resource.Account, error) {
	alias := r.GetRef().GetAlias()
	if alias == "missing" {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	backend := "project-local-oauth"
	if alias == "unsupported" {
		backend = "unknown"
	}
	return resource.Account_builder{Alias: alias, Agent: "codex", AuthBackend: backend, Retired: alias == "retired"}.Build(), nil
}

type preflightSessions struct {
	resource.SessionServiceClient
	items []*resource.Session
	err   error
}

func (s preflightSessions) List(context.Context, *resource.SessionListRequest, ...grpc.CallOption) (*resource.SessionListResponse, error) {
	return resource.SessionListResponse_builder{Items: s.items}.Build(), s.err
}
func fixtureSession(p *resource.Project, state string) *resource.Session {
	return resource.Session_builder{RuntimeId: "thread", Agent: "codex", Model: "original", ClientId: "creation", Project: p, Account: resource.Account_builder{Alias: "work", Agent: "codex", AuthBackend: "project-local-oauth"}.Build(), Status: resource.SessionStatus_builder{State: state}.Build()}.Build()
}

func TestConcurrentSessionSelection(t *testing.T) {
	list := []*api.Session{{Id: "one", ProjectId: "p", Agent: "claude", Account: "work", State: "working", CreateId: "first"}, {Id: "two", ProjectId: "p", Agent: "codex", Account: "personal", State: "idle", CreateId: "second"}}
	for _, tc := range []struct {
		r  *api.ProjectRequest
		id string
	}{
		{&api.ProjectRequest{NewSession: true, Agent: "claude", Account: "work", ClientId: "third"}, ""},
		{&api.ProjectRequest{NewSession: true, Agent: "claude", Account: "work", ClientId: "first"}, "one"},
		{&api.ProjectRequest{Agent: "codex", Account: "personal"}, "two"},
		{&api.ProjectRequest{Agent: "claude", Account: "personal"}, ""},
	} {
		_, s, err := chooseSession(list, "p", tc.r, false)
		if err != nil {
			t.Fatal(err)
		}
		id := ""
		if s != nil {
			id = s.Id
		}
		if id != tc.id {
			t.Fatalf("want %q got %q", tc.id, id)
		}
	}
}
func TestOpenFailsBeforeAnyProjectMutation(t *testing.T) {
	cases := []struct {
		name                  string
		r                     *api.ProjectRequest
		state, account, model string
		unregistered          bool
		want                  string
	}{
		{name: "first up", want: "--account", unregistered: true},
		{name: "registered empty project", want: "--account"},
		{name: "new", r: &api.ProjectRequest{NewSession: true}, want: "--account"},
		{name: "unknown account", account: "missing", want: "account not found"},
		{name: "unsupported backend", account: "unsupported", want: "auth backend"},
		{name: "retired account", account: "retired", want: "is retired"},
		{name: "retired account on first up", account: "retired", unregistered: true, want: "is retired"},
		{name: "agent mismatch", r: &api.ProjectRequest{Agent: "claude"}, account: "work", want: "agent does not match"},
		{name: "invalid model", account: "work", model: "bad model", want: "model must"},
		{name: "immutable model", state: "idle", model: "changed", want: "model is immutable"},
		{name: "immutable model before recreate", state: "idle", r: &api.ProjectRequest{Recreate: true, Confirmed: true}, model: "changed", want: "model is immutable"},
		{name: "alias of an existing project", r: &api.ProjectRequest{NewSession: true, Alias: "other"}, account: "work", want: "cxz project set --alias other alias"},
		{name: "name of an existing project", r: &api.ProjectRequest{NewSession: true, Name: "Other"}, account: "work", want: `cxz project set --name "Other" alias`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := resource.Project_builder{Id: projectid.Bytes("project"), Workspace: "/project", Alias: "alias"}.Build()
			projects := &preflightProjects{items: []*resource.Project{p}}
			if tc.unregistered {
				projects.items = nil
			}
			sessions := preflightSessions{}
			if tc.state != "" {
				sessions.items = []*resource.Session{fixtureSession(p, tc.state)}
			}
			c := &Client{projects: projects, sessions: sessions, Accounts: preflightAccounts{}}
			r := tc.r
			if r == nil {
				r = &api.ProjectRequest{}
			}
			r.Workspace = "/project"
			r.Account = tc.account
			r.Model = tc.model
			_, err := c.Open(context.Background(), r)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
			if projects.writes != 0 {
				t.Fatal("project mutated before validation")
			}
		})
	}
}

// `session new --alias` names a project it creates, and is no change to one that
// already has that name: a retry after a login passes the same flags again.
func TestNewSessionTakesTheNamesOfItsProject(t *testing.T) {
	p := resource.Project_builder{Id: projectid.Bytes("project"), Workspace: "/project", Alias: "alias", Name: "Name"}.Build()
	for name, tc := range map[string]struct {
		items []*resource.Project
		alias string
	}{
		"created":    {nil, "other"},
		"same names": {[]*resource.Project{p}, "alias"},
	} {
		t.Run(name, func(t *testing.T) {
			projects := &preflightProjects{items: tc.items}
			c := &Client{projects: projects, sessions: preflightSessions{}, Accounts: preflightAccounts{}}
			r := &api.ProjectRequest{Workspace: "/project", NewSession: true, Account: "work", Alias: tc.alias, Name: "Name"}
			if err := c.CheckOpen(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			if tc.items == nil {
				return
			}
			// The fixture has no Patch, so an attempt to rename would panic.
			if _, err := c.openProject(t.Context(), r); err != nil || projects.writes != 0 {
				t.Fatal(projects.writes, err)
			}
		})
	}
}

func TestExistingSessionAndPrepareOnlyNeedNoAccountFlag(t *testing.T) {
	p := resource.Project_builder{Id: projectid.Bytes("project"), Workspace: "/project", Alias: "alias"}.Build()
	for _, state := range []string{"idle", "working", "waiting_input", "stopped", "interrupted", "failed"} {
		projects := &preflightProjects{items: []*resource.Project{p}}
		c := &Client{projects: projects, sessions: preflightSessions{items: []*resource.Session{fixtureSession(p, state)}}, Accounts: preflightAccounts{}}
		r := &api.ProjectRequest{Workspace: "alias"}
		if err := c.CheckOpen(context.Background(), r); err != nil {
			t.Fatal(state, err)
		}
		if r.Account != "work" || r.Agent != "codex" || projects.writes != 0 {
			t.Fatal("existing identity not preserved", r)
		}
		if state == "idle" {
			s, err := c.Open(context.Background(), r)
			if err != nil || s.Id != "thread" {
				t.Fatal("live attach", err)
			}
		}
	}
	c := &Client{} // PrepareOnly without an account requires no session lookup.
	if err := c.CheckOpen(context.Background(), &api.ProjectRequest{PrepareOnly: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(context.Background(), &api.CreateRequest{}); !errors.Is(err, ErrAccountRequired) {
		t.Fatal(err)
	}
}

// Recreating is about the container, and a project with no sessions has
// nothing to resume: it is recreated as a project rather than refused for an
// account it does not need. Refusing it meant the one project in that state
// could not have its state migrated at all. See cxz#263.
func TestAProjectWithNoSessionsIsRecreatedWithoutAnAccount(t *testing.T) {
	p := resource.Project_builder{Id: projectid.Bytes("project"), Workspace: "/project", Alias: "alias"}.Build()
	projects := &preflightProjects{items: []*resource.Project{p}}
	c := &Client{projects: projects, sessions: preflightSessions{}, Accounts: preflightAccounts{}}
	r := &api.ProjectRequest{Workspace: "/project", Recreate: true, Confirmed: true}
	if err := c.CheckOpen(context.Background(), r); err != nil {
		t.Fatal("a project with no sessions was refused its own recreate:", err)
	}
	if !r.PrepareOnly {
		t.Fatal("the recreate was not turned into a project-only one, so it would go looking for a session")
	}

	// A project that does have sessions still asks which account, because then
	// the question is real.
	withSession := &Client{projects: &preflightProjects{items: []*resource.Project{p}}, sessions: preflightSessions{items: []*resource.Session{fixtureSession(p, "stopped")}}, Accounts: preflightAccounts{}}
	q := &api.ProjectRequest{Workspace: "/project", Recreate: true, Confirmed: true, Agent: "claude"}
	if err := withSession.CheckOpen(context.Background(), q); !errors.Is(err, ErrAccountRequired) {
		t.Fatal("a project with sessions stopped asking which account:", err)
	}
	if q.PrepareOnly {
		t.Fatal("a project with sessions was recreated without resuming any of them")
	}
}

func TestPreflightFailsClosedOnSessionLookupFailure(t *testing.T) {
	projects := &preflightProjects{items: []*resource.Project{resource.Project_builder{Id: projectid.Bytes("project"), Workspace: "/project"}.Build()}}
	c := &Client{projects: projects, sessions: preflightSessions{err: status.Error(codes.Unavailable, "offline")}}
	_, err := c.Open(context.Background(), &api.ProjectRequest{Workspace: "/project"})
	if status.Code(err) != codes.Unavailable || projects.writes != 0 {
		t.Fatal("lookup failure treated as no session", err)
	}
}

// Recreating is Remove and then Start. What Start would refuse is found out
// before there is no container any more.
func TestARefusedRecreateRemovesNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refusal error
		writes  int
	}{
		{"refused", status.Error(codes.InvalidArgument, "outside the project's workspace"), 0},
		{"asked", (&configtrust.Required{Findings: []string{"privileged"}}).GRPCStatus().Err(), 0},
		{"an older manager", status.Error(codes.Unimplemented, "unknown method Check"), 2},
		{"fine", nil, 2},
	} {
		p := resource.Project_builder{Id: projectid.Bytes("project"), Workspace: "/project"}.Build()
		projects := &preflightProjects{items: []*resource.Project{p}, refusal: tc.refusal}
		c := &Client{projects: projects, sessions: preflightSessions{}, Accounts: preflightAccounts{}}
		_, err := c.start(t.Context(), pr("project"), &api.ProjectRequest{Recreate: true, Confirmed: true})
		if projects.writes != tc.writes || (err != nil) != (tc.writes == 0) || err != nil && !errors.Is(err, tc.refusal) {
			t.Errorf("%s: %d calls, %v", tc.name, projects.writes, err)
		}
	}
}
