package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// remoteManager is somebody else's cxz, reached over TCP: the only kind of
// installation every platform's client can use.
type remoteManager struct {
	sessions []*resource.Session
	projects []*resource.Project
}

type remoteSessions struct {
	resource.UnimplementedSessionServiceServer
	*remoteManager
}
type remoteProjects struct {
	resource.UnimplementedProjectServiceServer
	*remoteManager
}

func (r remoteSessions) List(context.Context, *resource.SessionListRequest) (*resource.SessionListResponse, error) {
	return resource.SessionListResponse_builder{Items: r.sessions}.Build(), nil
}
func (r remoteSessions) Get(_ context.Context, q *resource.SessionGetRequest) (*resource.Session, error) {
	for _, s := range r.sessions {
		if name := q.GetRef(); s.GetRuntimeId() == name.GetRuntimeId() && name.GetRuntimeId() != "" || s.GetAlias() == name.GetAlias() && name.GetAlias() != "" {
			return s, nil
		}
	}
	return nil, status.Error(codes.NotFound, "Session not found")
}
func (r remoteProjects) List(context.Context, *resource.ProjectListRequest) (*resource.ProjectListResponse, error) {
	return resource.ProjectListResponse_builder{Items: r.projects}.Build(), nil
}
func (r remoteProjects) Get(_ context.Context, q *resource.ProjectGetRequest) (*resource.Project, error) {
	for _, p := range r.projects {
		if string(p.GetId()) == string(q.GetRef().GetId()) {
			return p, nil
		}
	}
	return nil, status.Error(codes.NotFound, "Project not found")
}

// serve returns the target to configure.
func (m *remoteManager) serve(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	resource.RegisterSessionServiceServer(g, remoteSessions{remoteManager: m})
	resource.RegisterProjectServiceServer(g, remoteProjects{remoteManager: m})
	go g.Serve(l)
	t.Cleanup(g.Stop)
	return "tcp://" + l.Addr().String()
}

func project(name, alias string) *resource.Project {
	return resource.Project_builder{Id: projectid.Bytes(name), Name: name, Alias: alias, Workspace: "/work/" + name}.Build()
}

const (
	lampID = "aaaaaaaaaaaaaaaaaaaaaaaa"
	rugID  = "bbbbbbbbbbbbbbbbbbbbbbbb"
	deskID = "cccccccccccccccccccccccc"
	oldID  = "dddddddddddddddddddddddd"
)

var longTitle = "Tidy\tthe\nshelf " + strings.Repeat("and then some more ", 10)

func at(minute int) *timestamppb.Timestamp {
	return timestamppb.New(time.Date(2026, 1, 2, 3, minute, 0, 0, time.UTC))
}

// remoteState is a client with two connections it can reach, home (the default)
// and work, and one that nobody answers.
func remoteState(t *testing.T, extra ...string) (state string) {
	t.Helper()
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_TOKEN_FILE", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	web, tools := project("Web shop", "web"), project("Tools", "tools")
	account := resource.Account_builder{Id: []byte("account"), Alias: "main"}.Build()
	session := func(id, alias, title string, p *resource.Project, updated int, s *resource.SessionStatus) *resource.Session {
		return resource.Session_builder{RuntimeId: id, Alias: alias, Name: title, Project: p, Agent: "claude", Account: account, DateCreated: at(0), DateUpdated: at(updated), Status: s}.Build()
	}
	question := []*resource.SessionEvent{resource.SessionEvent_builder{RunId: "run", RequestId: "1", Kind: "request", Text: "AskUserQuestion"}.Build()}
	home := &remoteManager{projects: []*resource.Project{web, tools}, sessions: []*resource.Session{
		session(oldID, "", "Finished", web, 5, resource.SessionStatus_builder{State: "stopped"}.Build()),
		session(lampID, "lamp", longTitle, web, 20, resource.SessionStatus_builder{State: "waiting_input", RunId: "run", Pending: question}.Build()),
		session(rugID, "rug", "Weave", tools, 40, resource.SessionStatus_builder{State: "working", RunId: "run"}.Build()),
	}}
	work := &remoteManager{projects: []*resource.Project{web}, sessions: []*resource.Session{
		session(deskID, "desk", "Sand it", web, 30, resource.SessionStatus_builder{State: "idle", RunId: "run"}.Build()),
		// An alias is one installation's: the other may have it too.
		session("eeeeeeeeeeeeeeeeeeeeeeee", "rug", "Another rug", web, 1, resource.SessionStatus_builder{State: "idle", RunId: "run"}.Build()),
	}}
	state = t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "token"), []byte(strings.Repeat("t", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	connections := map[string]any{"default": "home"}
	for name, target := range map[string]string{"home": home.serve(t), "work": work.serve(t)} {
		connections[name] = map[string]string{"target": target, "token_file": "token"}
	}
	for _, name := range extra {
		connections[name] = map[string]string{"target": "tcp://127.0.0.1:1", "token_file": "token"}
	}
	body, _ := json.Marshal(map[string]any{"connections": connections})
	if err := os.WriteFile(settings.Path(state), body, 0600); err != nil {
		t.Fatal(err)
	}
	return state
}

func listTSV(t *testing.T, newRoot rootFunc, state string, args ...string) [][]string {
	t.Helper()
	got := xlitest.Run(t, newRoot(state), append(args, "--format", "tsv")...)
	if got.Err != nil {
		t.Fatal(args, got.Err, got.Stderr)
	}
	var rows [][]string
	for _, line := range strings.Split(strings.TrimSuffix(got.Stdout, "\n"), "\n") {
		if line != "" {
			rows = append(rows, strings.Split(line, "\t"))
		}
	}
	return rows
}
func column(rows [][]string, i int) (cells []string) {
	for _, r := range rows {
		cells = append(cells, r[i])
	}
	return cells
}

func TestSessionListTSVIsStable(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		rows := listTSV(t, newRoot, remoteState(t), "session", "ls")
		title := strings.NewReplacer("\t", " ", "\n", " ").Replace(longTitle)
		want := [][]string{
			{rugID, "rug", "Tools", "Weave", "working", "", "claude", "main", "2026-01-02T03:40:00Z", "", "/work/Tools"},
			{lampID, "lamp", "Web shop", title, "waiting_input", "question", "claude", "main", "2026-01-02T03:20:00Z", "", "/work/Web shop"},
			{oldID, "", "Web shop", "Finished", "stopped", "", "claude", "main", "2026-01-02T03:05:00Z", "", "/work/Web shop"},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Fatalf("got  %q\nwant %q", rows, want)
		}
		if n := len(strings.Split(sessionColumns, ", ")); n != len(want[0]) {
			t.Fatal("the help names", n, "columns")
		}
	})
}

func TestSessionListFilters(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		for name, tc := range map[string]struct{ args, want []string }{
			"by project name":      {[]string{"--project", "Web shop"}, []string{lampID, oldID}},
			"by project alias":     {[]string{"--project", "tools"}, []string{rugID}},
			"by several projects":  {[]string{"--project", "tools", "--project", "web"}, []string{rugID, lampID, oldID}},
			"by state":             {[]string{"--status", "stopped"}, []string{oldID}},
			"by several states":    {[]string{"--status", "stopped", "--status", "working"}, []string{rugID, oldID}},
			"by project and state": {[]string{"--project", "web", "--status", "working"}, nil},
		} {
			// The root's --state is the client's directory; a filter must not
			// be taken for it, wherever the directory is given.
			for _, before := range [][]string{nil, {"--state", state}} {
				root := state
				if before != nil {
					root = t.TempDir()
				}
				args := append(append(slices.Clone(before), "session", "ls"), tc.args...)
				if got := column(listTSV(t, newRoot, root, args...), 0); !slices.Equal(got, tc.want) {
					t.Errorf("%s %v: %q, want %q", name, before, got, tc.want)
				}
			}
		}
		for want, args := range map[string][]string{
			`unknown project "nope"`:    {"--project", "nope"},
			"state must be one of":      {"--status", "sleeping"},
			"format must be":            {"--format", "yaml"},
			"--all-connections lists":   {"--all-connections"},
			"unknown project \"nope2\"": {"--project", "nope2", "--status", "idle"},
		} {
			prefix := []string{"session", "ls"}
			if args[0] == "--all-connections" {
				prefix = []string{"--endpoint", "home", "session", "ls"}
			}
			if got := xlitest.Run(t, newRoot(state), append(prefix, args...)...); got.Err == nil || !strings.Contains(got.Err.Error(), want) {
				t.Errorf("%v: %v", args, got.Err)
			}
		}
	})
}

// What the filter was called before is still the filter after the command's
// name and the client's directory before it, and is not offered to anyone.
func TestSessionListOldStateFilter(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		got := xlitest.Run(t, newRoot(t.TempDir()), "--state", state, "session", "ls", "--status", "working", "--state", "stopped", "--format", "tsv")
		if got.Err != nil || !strings.Contains(got.Stdout, rugID) || !strings.Contains(got.Stdout, oldID) || strings.Contains(got.Stdout, lampID) {
			t.Fatal(got)
		}
		if !strings.Contains(got.Stderr, "use --status") {
			t.Fatal(got.Stderr)
		}
		if got := xlitest.Run(t, newRoot(state), "session", "ls", "--status", "working"); strings.Contains(got.Stderr, "deprecated") {
			t.Fatal(got.Stderr)
		}
		if got := xlitest.Run(t, newRoot(state), "session", "ls", "--help"); got.Err != nil || !strings.Contains(got.Stdout+got.Stderr, "--status") || strings.Contains(got.Stdout+got.Stderr, "--state") {
			t.Fatal(got)
		}
		if got := xlitest.Complete(t, newRoot(state), "session ls --sta"); got.Err != nil || got.Has("--state") {
			t.Fatalf("%+v", got)
		}
	})
}

func TestSessionListAcrossConnections(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t, "gone")
		rows := listTSV(t, newRoot, state, "session", "ls", "--all-connections")
		if got := column(rows, 0); !slices.Equal(got, []string{"home::" + rugID, "work::" + deskID, "home::" + lampID, "home::" + oldID, "work::eeeeeeeeeeeeeeeeeeeeeeee"}) {
			t.Fatal(got)
		}
		if got := column(rows, 9); !slices.Equal(got, []string{"home", "work", "home", "home", "work"}) {
			t.Fatal(got)
		}
		// The one that is off is named, and does not fail the rest.
		if got := xlitest.Run(t, newRoot(state), "session", "ls", "--all-connections"); got.Err != nil || !strings.Contains(got.Stderr, "gone was not listed") {
			t.Fatal(got)
		}
		// Only one of them has this project, which is enough.
		if got := column(listTSV(t, newRoot, state, "session", "ls", "--all-connections", "--project", "tools"), 0); !slices.Equal(got, []string{"home::" + rugID}) {
			t.Fatal(got)
		}
		if got := xlitest.Run(t, newRoot(state), "session", "ls", "--all-connections", "--project", "nope"); got.Err == nil || !strings.Contains(got.Err.Error(), "unknown project") {
			t.Fatal(got.Err)
		}
		// What a named connection lists is found again without naming it.
		if got := column(listTSV(t, newRoot, state, "--endpoint", "work", "session", "ls"), 0)[0]; got != "work::"+deskID {
			t.Fatal(got)
		}
		if got := xlitest.Run(t, newRoot(t.TempDir()), "session", "ls", "--all-connections"); got.Err == nil || !strings.Contains(got.Err.Error(), "no connections are configured") {
			t.Fatal(got.Err)
		}
	})
}

// Scripts read this: what was there stays under the same name.
func TestSessionListJSONOnlyGrows(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		for _, args := range [][]string{{"session", "ls", "--format", "json"}, {"--format", "json", "session", "ls"}} {
			got := xlitest.Run(t, newRoot(state), args...)
			var out struct {
				Sessions []map[string]any `json:"sessions"`
			}
			if got.Err != nil || json.Unmarshal([]byte(got.Stdout), &out) != nil || len(out.Sessions) != 3 {
				t.Fatal(args, got)
			}
			lamp := out.Sessions[1]
			for name, want := range map[string]any{"id": lampID, "alias": "lamp", "title": longTitle, "state": "waiting_input", "run_id": "run", "project_name": "Web shop", "account": "main", "ref": lampID, "attention": "question", "updated_at": float64(at(20).AsTime().UnixMilli())} {
				if lamp[name] != want {
					t.Errorf("%s is %v, want %v", name, lamp[name], want)
				}
			}
		}
		got := xlitest.Run(t, newRoot(state), "session", "ls", "--status", "failed", "--format", "json")
		if got.Err != nil || strings.TrimSpace(got.Stdout) != "{}" {
			t.Fatal(got)
		}
	})
}

func TestSessionListTable(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		got := xlitest.Run(t, newRoot(state), "session", "ls")
		lines := strings.Split(strings.TrimSpace(got.Stdout), "\n")
		if got.Err != nil || len(lines) != 4 || strings.Join(strings.Fields(lines[0]), " ") != "ALIAS ID PROJECT TITLE AGENT ACCOUNT STATE ATTENTION ACTIVE" {
			t.Fatal(got)
		}
		if !strings.Contains(lines[2], "question") || !strings.Contains(lines[2], "d ago") || strings.Contains(got.Stdout, longTitle) {
			t.Fatal(got.Stdout)
		}
		if got := xlitest.Run(t, newRoot(state), "session", "ls", "--status", "failed"); got.Err != nil || got.Stdout != "No results.\n" {
			t.Fatal(got)
		}
		now := at(0).AsTime()
		for d, want := range map[time.Duration]string{0: "now", 5 * time.Minute: "5m ago", 47 * time.Hour: "47h ago", 72 * time.Hour: "3d ago"} {
			if got := age(now.Add(-d).UnixMilli(), now); got != want {
				t.Errorf("%s: %q, want %q", d, got, want)
			}
		}
	})
}

func TestSessionCompletion(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		got := xlitest.Complete(t, newRoot(state), "chat ")
		if got.Err != nil || !got.Has("lamp") || !got.Has(lampID) || !got.Has(oldID) || got.Has("desk") {
			t.Fatalf("%+v", got)
		}
		for _, c := range got.Candidates {
			if c.Value == "rug" && c.Desc != "Weave · Tools · working" {
				t.Fatal(c)
			}
		}
		if got := xlitest.Complete(t, newRoot(state), "--endpoint work chat "); got.Err != nil || !got.Has("desk") || got.Has("lamp") {
			t.Fatalf("%+v", got)
		}
		if got := xlitest.Complete(t, newRoot(state), "session ls --status "); got.Err != nil || !got.Has("waiting_input") {
			t.Fatalf("%+v", got)
		}
		// Nothing to ask is nothing to offer, quietly.
		for _, line := range []string{"chat ", "--endpoint ssh://nowhere.invalid chat ", "--endpoint tcp://127.0.0.1:1 chat "} {
			if got := xlitest.Complete(t, newRoot(t.TempDir()), line); got.Err != nil || len(got.Candidates) != 0 {
				t.Fatalf("%q: %+v", line, got)
			}
		}
	})
}
