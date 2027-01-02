package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestMain stands for the pod that a Manager reaches by running this executable
// again, see kube.Command: it has the agent the project chose and no newer one.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "_kube-exec" {
		if os.Args[len(os.Args)-1] == "--version" && os.Getenv("CXZ_TEST_NO_AGENT") == "" {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "not in this pod")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// forkableRuntime is a project's runtime at its own address, with its own state
// and its own replica of the resources, as a container or a pod has them.
func forkableRuntime(t *testing.T, ip string, sessions ...string) (string, *Server, lifecycle.Layer) {
	t.Helper()
	s, work := forkRuntime(t), t.TempDir()
	p, err := s.RegisterProject(t.Context(), work, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range forkSessions {
		if len(sessions) == 0 || id != sessions[0] {
			if _, err = s.db.Exec("DELETE FROM sessions WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			continue
		}
		m, err := s.manifest(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		m.Workspace, m.ProjectID = work, p.Id
		m.AuthBinding = accounts.BindingID(m.ProjectID, m.Account, m.AuthBackend)
		raw, _ := json.Marshal(m)
		if _, err = s.db.Exec("UPDATE sessions SET manifest=? WHERE id=?", raw, id); err != nil {
			t.Fatal(err)
		}
		if err = core.WriteJSON(filepath.Join(core.Dir(s.root, id), "session.json"), m); err != nil {
			t.Fatal(err)
		}
	}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "runtime.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stack, err := lifecycle.Build(t.Context(), db, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) == 0 {
		if err = os.RemoveAll(filepath.Join(s.root, "session-profiles")); err != nil {
			t.Fatal(err)
		}
		for _, id := range forkSessions {
			if err = os.RemoveAll(core.Dir(s.root, id)); err != nil {
				t.Fatal(err)
			}
		}
		// What a runtime without sessions does for its own project at startup.
		if _, err = stack.Project().Add(t.Context(), resource.ProjectAddRequest_builder{Workspace: work}.Build()); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", ip+":7348")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(servingOptions(t.Context())...)
	resource.RegisterServer(g, stack)
	go g.Serve(ln)
	t.Cleanup(g.Stop)
	layer, _ := resource.Find[lifecycle.Layer](stack)
	return p.Id, s, layer
}

// A Manager in front of two projects, each with a runtime of its own. Docker and
// the cluster are only asked where the two are and to run the agent there.
type forkingManager struct {
	stack               resource.Server
	manager             *workspace.Manager
	registry            *sql.DB
	from, to            string
	source, destination *Server
	replica             lifecycle.Layer
	// stop has Docker or the cluster say that the project is not running.
	stop func(project string, stopped bool)
}

func newForkingManager(t *testing.T, kind string, ips [2]string) forkingManager {
	t.Helper()
	owner := strings.Repeat("0123456789ab", 2)
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_OWNER", owner)
	t.Setenv("CXZ_BACKEND", "")
	t.Setenv("CXZ_TEST_NO_AGENT", "")
	f := forkingManager{}
	f.from, f.source, f.replica = forkableRuntime(t, ips[0], forkSessions[0])
	f.to, f.destination, _ = forkableRuntime(t, ips[1])

	root, bin := t.TempDir(), t.TempDir()
	var mu sync.Mutex
	pods, manifests := map[string]map[string]any{}, map[string][]byte{}
	containers := map[string]string{f.from: "container0", f.to: "container1"}
	inspect := func(project string, running bool) {
		container := containers[project]
		ip := ips[0]
		if project == f.to {
			ip = ips[1]
		}
		labels := map[string]string{"devcontainer.local_folder": "/work/" + container, "cxz.owner": owner, "cxz.project": project}
		raw, _ := json.Marshal([]any{map[string]any{"Id": container, "Config": map[string]any{"Labels": labels}, "State": map[string]any{"Running": running, "Status": "running"}, "NetworkSettings": map[string]any{"Networks": map[string]any{"net": map[string]string{"IPAddress": ip}}}}})
		if err := os.WriteFile(filepath.Join(bin, container), raw, 0600); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		pods[project] = map[string]any{"metadata": map[string]any{"labels": labels}, "status": map[string]any{"phase": "Running", "podIP": ip, "containerStatuses": []any{map[string]any{"name": "runtime", "ready": running}}}}
	}
	f.stop = func(project string, stopped bool) { inspect(project, !stopped) }
	for _, project := range []string{f.from, f.to} {
		inspect(project, true)
		container := containers[project]
		state := filepath.Join(root, "projects", project, "state")
		if err := os.MkdirAll(state, 0700); err != nil {
			t.Fatal(err)
		}
		p := workspace.Project{ID: project, Workspace: "/work/" + container, Name: container, ContainerID: container, Network: "net", Token: "token", RemoteUser: "dev"}
		if err := core.WriteJSON(filepath.Join(root, "projects", project, "project.json"), p); err != nil {
			t.Fatal(err)
		}
		manifests[project], _ = json.Marshal(workspace.Runtime{ProjectID: project, Workspace: "/work", Token: "token", Claude: "/tools/claude"})
		if err := os.WriteFile(filepath.Join(state, "runtime.json"), manifests[project], 0600); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "docker" {
		script := `#!/bin/sh
for last; do :; done
case "$1 $last" in
"ps "*) echo container0; echo container1 ;;
"inspect "*) cat "` + bin + `/$last" ;;
"exec --version") [ -z "$CXZ_TEST_NO_AGENT" ] ;;
*) echo "not in this container" >&2; exit 90 ;;
esac
`
		if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	} else {
		cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			for project, pod := range pods {
				if !strings.Contains(r.URL.String(), project) {
					continue
				}
				switch {
				case strings.Contains(r.URL.Path, "/secrets/"):
					_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string][]byte{"runtime.json": manifests[project]}})
				case strings.HasSuffix(r.URL.Path, "/pods"):
					_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{pod}})
				default:
					_ = json.NewEncoder(w).Encode(pod)
				}
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{pods[f.from], pods[f.to]}})
		}))
		t.Cleanup(cluster.Close)
		file := filepath.Join(t.TempDir(), "kubeconfig")
		text := fmt.Sprintf("current-context: c\nclusters: [{name: c, cluster: {server: %q}}]\nusers: [{name: c, user: {token: t}}]\ncontexts: [{name: c, context: {cluster: c, user: c, namespace: ns}}]\n", cluster.URL)
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CXZ_BACKEND", "kubernetes")
		t.Setenv("CXZ_MANAGER_IMAGE", "cxz:test")
		t.Setenv("KUBERNETES_SERVICE_HOST", "")
		t.Setenv("KUBECONFIG", file)
	}
	registry, err := sql.Open("sqlite3", filepath.Join(root, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { registry.Close() })
	f.registry = registry
	if f.manager, err = workspace.New(registry, root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.manager.Close)
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(root, "manager.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if f.stack, err = lifecycle.Build(t.Context(), db, &Server{manager: f.manager}, nil, lifecycle.Options{Manager: true}); err != nil {
		t.Fatal(err)
	}
	if page, err := f.stack.Session().List(t.Context(), &resource.SessionListRequest{}); err != nil || len(page.GetItems()) != 1 {
		t.Fatal("the Manager does not see the source", page, err)
	}
	if _, err = f.stack.Account().Add(t.Context(), resource.AccountAddRequest_builder{Alias: "away", Agent: "claude", AuthBackend: accounts.ProjectLocalOAuth}.Build()); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f forkingManager) fork(t *testing.T, client, run, project, account string, more ...string) (*resource.Session, error) {
	t.Helper()
	all := true
	r := resource.SessionForkRequest_builder{Ref: resource.SessionRef_builder{RuntimeId: &forkSessions[0]}.Build(), RunId: &run, ClientId: &client}
	if project != "" {
		r.Project, r.Account = projectid.Ref(project), aliasRef(account)
	}
	if len(more) == 2 {
		r.Name, r.Alias = &more[0], &more[1]
	}
	v, err := f.stack.Session().Fork(t.Context(), r.Build())
	if err != nil {
		return nil, err
	}
	return f.stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{Id: v.GetId()}.Build(), Select: resource.SessionSelect_builder{All: &all, Project: resource.ProjectSelect_builder{All: &all}.Build(), Account: resource.AccountSelect_builder{All: &all}.Build()}.Build()}.Build())
}

func TestForkIntoAnotherProjectThroughTheManager(t *testing.T) {
	for n, kind := range []string{"docker", "kubernetes"} {
		t.Run(kind, func(t *testing.T) {
			f := newForkingManager(t, kind, [2]string{fmt.Sprintf("127.73.49.%d", 2*n+1), fmt.Sprintf("127.73.49.%d", 2*n+2)})
			if _, err := f.manager.SetSessionTitle(t.Context(), forkSessions[0], "Called this here"); err != nil {
				t.Fatal(err)
			}
			at := func(v *resource.Session, project, account string) {
				t.Helper()
				if !projectid.Same(projectid.String(v.GetProject().GetId()), project) || v.GetAccount().GetAlias() != account || v.GetStatus().GetState() != "stopped" {
					t.Fatal("the child is not where it was asked for", v)
				}
			}
			// A refusal leaves both projects as they were.
			refused := func(what string, code codes.Code, says string, fork func() (*resource.Session, error)) {
				t.Helper()
				before := [2][]string{sessionsUnder(t, f.source.root), sessionsUnder(t, f.destination.root)}
				if _, err := fork(); status.Code(err) != code || !strings.Contains(err.Error(), says) {
					t.Fatalf("%s: %v", what, err)
				}
				if after := [2][]string{sessionsUnder(t, f.source.root), sessionsUnder(t, f.destination.root)}; !reflect.DeepEqual(before, after) {
					t.Fatalf("%s left something: %v, was %v", what, after, before)
				}
			}

			// Beside the source, where it always worked.
			for _, c := range [][3]string{{"plain", "", "work"}, {"here", f.from, "away"}} {
				v, err := f.fork(t, c[0], "run", c[1], c[2])
				if err != nil {
					t.Fatal(c, err)
				}
				at(v, f.from, c[2])
			}

			refused("a stale run", codes.FailedPrecondition, "stale run_id", func() (*resource.Session, error) { return f.fork(t, "stale", "before", f.to, "away") })
			refused("a client id of the other project", codes.AlreadyExists, "client_id reused", func() (*resource.Session, error) { return f.fork(t, "plain", "run", f.to, "away") })
			for _, project := range []string{f.from, f.to} {
				f.stop(project, true)
				refused("a stopped project", codes.FailedPrecondition, "needs both running: container", func() (*resource.Session, error) { return f.fork(t, "stopped", "run", f.to, "away") })
				f.stop(project, false)
			}
			t.Setenv("CXZ_TEST_NO_AGENT", "1")
			refused("no agent", codes.FailedPrecondition, "project container1 cannot run the conversation: prepare claude CLI", func() (*resource.Session, error) { return f.fork(t, "agentless", "run", f.to, "away") })
			t.Setenv("CXZ_TEST_NO_AGENT", "")
			// The copy is under way when it fails, in the runtime that makes the child.
			transcript := filepath.Join(accounts.Config(accounts.SessionRoot(f.source.root, "create-a"), "work"), "projects", "workspace", "thread.jsonl")
			if err := os.Rename(transcript, transcript+".away"); err != nil {
				t.Fatal(err)
			}
			refused("a source without its transcript", codes.FailedPrecondition, "no such file", func() (*resource.Session, error) { return f.fork(t, "broken", "run", f.to, "away") })
			if err := os.Rename(transcript+".away", transcript); err != nil {
				t.Fatal(err)
			}

			child, err := f.fork(t, "elsewhere", "run", f.to, "away")
			if err != nil {
				t.Fatal(err)
			}
			at(child, f.to, "away")
			if child.GetName() != "Called this here" {
				t.Fatal("the child lost the title the Manager has", child.GetName())
			}
			named, err := f.fork(t, "named", "run", f.to, "work", "Second direction", "juniper")
			if err != nil {
				t.Fatal(err)
			}
			at(named, f.to, "work")
			if named.GetName() != "Second direction" || named.GetAlias() != "juniper" {
				t.Fatal("the child is not called what was asked for", named)
			}
			refused("a taken alias", codes.AlreadyExists, "alias", func() (*resource.Session, error) { return f.fork(t, "taken", "run", f.to, "away", "", "juniper") })

			// Made, and not recorded. The same request finishes it.
			if _, err = f.registry.Exec("CREATE TRIGGER full BEFORE UPDATE ON projects BEGIN SELECT RAISE(ABORT, 'disk full'); END"); err != nil {
				t.Fatal(err)
			}
			if _, err = f.fork(t, "unrecorded", "run", f.to, "away", "Third direction", "willow"); err == nil || !strings.Contains(err.Error(), "disk full") {
				t.Fatal("recording the child did not fail", err)
			}
			if _, err = f.registry.Exec("DROP TRIGGER full"); err != nil {
				t.Fatal(err)
			}
			before := sessionsUnder(t, f.destination.root)
			late, err := f.fork(t, "unrecorded", "run", f.to, "away", "Third direction", "willow")
			if err != nil {
				t.Fatal(err)
			}
			at(late, f.to, "away")
			if late.GetName() != "Third direction" || late.GetAlias() != "willow" || !slices.Equal(before, sessionsUnder(t, f.destination.root)) {
				t.Fatal("the request was not finished but made anew", late)
			}
			if found, err := f.manager.Get(t.Context(), late.GetRuntimeId()); err != nil || !projectid.Same(found.ProjectId, f.to) {
				t.Fatal("the Manager does not find the child", found, err)
			}

			// It is the destination's, whole, and without the login of the source.
			made, err := f.destination.manifest(t.Context(), child.GetRuntimeId())
			if err != nil || made.ProjectID != f.to || made.CreateID != "elsewhere" || made.Account != "away" || made.Fork == nil || made.Fork.SessionID != forkSessions[0] || made.Fork.RunID != "run" {
				t.Fatal(made, err)
			}
			if _, err = f.source.manifest(t.Context(), child.GetRuntimeId()); err == nil {
				t.Fatal("the source's project has the child as well")
			}
			if text, err := os.ReadFile(made.Fork.NativePath); err != nil || string(text) != "said\n" {
				t.Fatal("the child has no transcript", string(text), err)
			}
			events, err := storedEvents(t.Context(), f.destination.root, child.GetRuntimeId())
			if err != nil || !slices.ContainsFunc(events, func(e core.Event) bool { return e.Kind == "input" && e.Text == "said" }) {
				t.Fatal("the child has no history", events, err)
			}
			if err = filepath.WalkDir(f.destination.root, func(path string, e os.DirEntry, err error) error {
				if err != nil || !e.Type().IsRegular() {
					return err
				}
				if text, _ := os.ReadFile(path); strings.Contains(string(text), "synthetic") {
					t.Error("the login was copied, in", path)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			// The source runs: it cannot be forked elsewhere, and what was forked
			// already is still the answer to the request that did it.
			var live forkingSupervisor
			live.start(t, f.source, forkSessions[0])
			if err = f.replica.RefreshSession(t.Context(), forkSessions[0]); err != nil {
				t.Fatal(err)
			}
			refused("a running source", codes.FailedPrecondition, "stop the session before forking it into another project", func() (*resource.Session, error) { return f.fork(t, "running", "run", f.to, "away") })
			if _, err = f.manager.SetSessionTitle(t.Context(), child.GetRuntimeId(), "Renamed since"); err != nil {
				t.Fatal(err)
			}
			again, err := f.fork(t, "elsewhere", "run", f.to, "away", "Another name", "")
			if err != nil || again.GetRuntimeId() != child.GetRuntimeId() || again.GetName() != "Renamed since" {
				t.Fatal("the same request did not answer its child", again, err)
			}
			refused("a client id of another run", codes.AlreadyExists, "client_id reused", func() (*resource.Session, error) { return f.fork(t, "elsewhere", "later", f.to, "away") })
		})
	}
}
