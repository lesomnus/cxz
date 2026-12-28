//go:build !windows

package main

import (
	"context"
	"fmt"
	"github.com/lesomnus/cxz/internal/projectid"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lesomnus/cxz/internal/projectstate"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
)

type allStub struct {
	resource.UnimplementedProjectServiceServer
	items []*resource.Project
	fail  map[string]bool

	mu        sync.Mutex
	recreated []string
	upped     []string
}

func ownedProject(id, workspace, state string) *resource.Project {
	return resource.Project_builder{Id: projectid.Bytes(id), Workspace: workspace, Name: id, Alias: id,
		Status: resource.ProjectStatus_builder{ContainerState: projectstate.Of(state), ContainerId: "container-" + id}.Build()}.Build()
}

func (s *allStub) List(context.Context, *resource.ProjectListRequest) (*resource.ProjectListResponse, error) {
	return resource.ProjectListResponse_builder{Items: s.items}.Build(), nil
}

func (allInstallationStub) ForeignContainers(context.Context, *resource.ForeignContainersRequest) (*resource.ForeignContainersReply, error) {
	return resource.ForeignContainersReply_builder{Items: []*resource.ForeignContainer{
		resource.ForeignContainer_builder{ContainerId: ptr("container-theirs"), Workspace: ptr("/work/theirs"), Name: ptr("theirs")}.Build(),
	}}.Build(), nil
}

func (s *allStub) Get(_ context.Context, r *resource.ProjectGetRequest) (*resource.Project, error) {
	for _, p := range s.items {
		if projectid.String(p.GetId()) == projectid.RefString(r.GetRef()) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no project %s", projectid.RefString(r.GetRef()))
}

// Devcontainer settings and foreign containers are the installation's, so this
// fixture answers them on that service instead. See
// docs/plans/service-boundaries.md.
type allInstallationStub struct {
	resource.UnimplementedInstallationServiceServer
	*allStub
}

func (allInstallationStub) SaveDevcontainer(context.Context, *resource.SaveDevcontainerRequest) (*resource.InstallationReceipt, error) {
	return &resource.InstallationReceipt{}, nil
}

func (s *allStub) Check(ctx context.Context, r *resource.ProjectStartRequest) (*resource.ProjectCheckReply, error) {
	if _, err := s.Get(ctx, resource.ProjectGetRequest_builder{Ref: r.GetRef()}.Build()); err != nil {
		return nil, err
	}
	return &resource.ProjectCheckReply{}, nil
}

func (s *allStub) Start(_ context.Context, r *resource.ProjectStartRequest) (*resource.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.Get(context.Background(), resource.ProjectGetRequest_builder{Ref: r.GetRef()}.Build())
	if err != nil {
		return nil, err
	}
	s.upped = append(s.upped, v.GetAlias())
	return s.Get(context.Background(), resource.ProjectGetRequest_builder{Ref: r.GetRef()}.Build())
}

// Recreating is RemoveContainer then CreateContainer, so what the stub records
// as "recreated" is what the client removed first.
func (s *allStub) Remove(_ context.Context, r *resource.ProjectControl) (*resource.Project, error) {
	v, err := s.Get(context.Background(), resource.ProjectGetRequest_builder{Ref: r.GetRef()}.Build())
	if err != nil {
		return nil, err
	}
	id := v.GetAlias()
	s.mu.Lock()
	s.recreated = append(s.recreated, id)
	s.mu.Unlock()
	if s.fail[id] {
		return nil, fmt.Errorf("image build failed")
	}
	return s.Get(context.Background(), resource.ProjectGetRequest_builder{Ref: r.GetRef()}.Build())
}

func (s *allStub) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.recreated...)
}

func allProjectsCLI(t *testing.T, stub resource.ProjectServiceServer) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "run"), 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(root, "run", "daemon.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	resource.RegisterProjectServiceServer(server, stub)
	resource.RegisterInstallationServiceServer(server, allInstallationStub{})
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	return root
}

// The sentinel targets every running owned project, and only those: a stopped
// project has no container to replace and is not this command's to start, and a
// foreign container belongs to another owner.
func TestRecreateAllTakesEveryRunningOwnedProject(t *testing.T) {
	stub := &allStub{items: []*resource.Project{
		ownedProject("web", "/work/web", "running"),
		ownedProject("api", "/work/api", "running"),
		ownedProject("archive", "/work/archive", "absent"),
		ownedProject("paused", "/work/paused", "stopped"),
	}}
	root := allProjectsCLI(t, stub)

	// Without --yes it is a review, and nothing is touched.
	got := xlitest.Run(t, newRoot(root), "project", "recreate", allProjects)
	if got.Err == nil || !strings.Contains(got.Err.Error(), "--yes") {
		t.Fatal("recreate all ran unconfirmed:", got.Err)
	}
	for _, want := range []string{"/work/api", "/work/web", "2 projects", "2 not running", "1 foreign"} {
		if !strings.Contains(got.Stderr, want) {
			t.Fatalf("preview is missing %q: %s", want, got.Stderr)
		}
	}
	if strings.Contains(got.Stderr, "/work/paused") || strings.Contains(got.Stderr, "/work/theirs") {
		t.Fatal("preview targeted a project it must skip:", got.Stderr)
	}
	if len(stub.calls()) != 0 {
		t.Fatal("the review recreated something:", stub.calls())
	}

	got = xlitest.Run(t, newRoot(root), "project", "recreate", "--yes", allProjects)
	if got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	if allProjects != "@all" {
		t.Fatal("the documented spelling changed:", allProjects)
	}
	// Alphabetical by workspace, so a run reads the same way twice.
	if calls := stub.calls(); strings.Join(calls, ",") != "api,web" {
		t.Fatal("wrong targets or order:", calls)
	}
	// Each target is removed and then created again, by the client, in that
	// order.
	if strings.Join(stub.upped, ",") != "api,web" {
		t.Fatal("recreate did not create the containers it removed:", stub.upped)
	}
	for _, want := range []string{"recreated " + projectid.Canonical("api") + " /work/api", "recreated " + projectid.Canonical("web") + " /work/web"} {
		if !strings.Contains(got.Stdout, want) {
			t.Fatalf("missing %q: %s", want, got.Stdout)
		}
	}
}

// One project failing is not the others' failure, but it must not be reported
// as success either: everything is attempted, and the command still fails.
func TestRecreateAllContinuesPastAFailure(t *testing.T) {
	stub := &allStub{items: []*resource.Project{
		ownedProject("api", "/work/api", "running"),
		ownedProject("web", "/work/web", "running"),
		ownedProject("zero", "/work/zero", "running"),
	}, fail: map[string]bool{"web": true}}
	root := allProjectsCLI(t, stub)
	got := xlitest.Run(t, newRoot(root), "project", "recreate", "--yes", allProjects)
	if got.Err == nil {
		t.Fatal("a failed project was reported as success")
	}
	if !strings.Contains(got.Err.Error(), "/work/web") || !strings.Contains(got.Err.Error(), "1 of 3") {
		t.Fatal("the failure does not name what failed:", got.Err)
	}
	if calls := stub.calls(); strings.Join(calls, ",") != "api,web,zero" {
		t.Fatal("a failure stopped the remaining projects:", calls)
	}
	if !strings.Contains(got.Stdout, "recreated "+projectid.Canonical("zero")) {
		t.Fatal("the project after the failure was not reported:", got.Stdout)
	}
}

func TestRecreateAllRefusesPerProjectSettings(t *testing.T) {
	stub := &allStub{items: []*resource.Project{ownedProject("web", "/work/web", "running")}}
	root := allProjectsCLI(t, stub)
	for _, flag := range [][]string{{"--config", "devcontainer.json"}, {"--alias", "one"}, {"--name", "One"}, {"--account", "work"}, {"--model", "opus"}, {"--agent", "codex"}} {
		args := append([]string{"project", "recreate", "--yes"}, flag...)
		got := xlitest.Run(t, newRoot(root), append(args, allProjects)...)
		if got.Err == nil || !strings.Contains(got.Err.Error(), flag[0]) {
			t.Fatalf("%v: %v", flag, got.Err)
		}
	}
	if len(stub.calls()) != 0 {
		t.Fatal("a refused flag still recreated something:", stub.calls())
	}
}

// "!all" reads the same and has to be quoted in a shell, so it is accepted
// rather than resolved as a project that does not exist.
func TestQuotedBangSpellingIsTheSameTarget(t *testing.T) {
	stub := &allStub{items: []*resource.Project{ownedProject("web", "/work/web", "running")}}
	root := allProjectsCLI(t, stub)
	got := xlitest.Run(t, newRoot(root), "project", "recreate", "--yes", "!all")
	if got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	if calls := stub.calls(); strings.Join(calls, ",") != "web" {
		t.Fatal("!all did not reach every project:", calls)
	}
}

// The sentinel is only a sentinel where it means something; everywhere else it
// says so rather than being resolved as a path.
func TestAllSentinelIsRecreateOnly(t *testing.T) {
	stub := &allStub{items: []*resource.Project{ownedProject("web", "/work/web", "running")}}
	root := allProjectsCLI(t, stub)
	// `session new` never reaches this: it is refused earlier for having no
	// --account, which is its own message and the right one.
	for _, command := range [][]string{{"project", "up"}, {"project", "remove"}} {
		got := xlitest.Run(t, newRoot(root), append(command, allProjects)...)
		if got.Err == nil || !strings.Contains(got.Err.Error(), "only by cxz project recreate") {
			t.Fatalf("%v: %v", command, got.Err)
		}
	}
	if len(stub.upped) != 0 || len(stub.calls()) != 0 {
		t.Fatal("the sentinel reached the API")
	}
}
