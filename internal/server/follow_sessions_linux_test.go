package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
)

// followedRuntime is a project runtime as a manager meets it: a journal, the
// observer that reads it, and the server on the project's address.
type followedRuntime struct {
	mu      sync.Mutex // held while recording
	id      string
	project string
	log     *recordingLog
	address string
	root    string
	stack   resource.Server
	server  *grpc.Server
	// erased runs once a session is erased here and the caller is not told yet.
	erased func() error
}

func (r *followedRuntime) start(t *testing.T) {
	t.Helper()
	var ln net.Listener
	var err error
	if !testwait.Until(t, func() bool { ln, err = net.Listen("tcp", r.address); return err == nil }) {
		t.Fatal(err)
	}
	r.server = grpc.NewServer(append(servingOptions(t.Context()), grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		v, err := next(ctx, req)
		if r.erased != nil && err == nil && strings.HasSuffix(info.FullMethod, "SessionService/Erase") {
			err = r.erased()
		}
		return v, err
	}))...)
	resource.RegisterServer(r.server, r.stack)
	go r.server.Serve(ln)
	t.Cleanup(r.server.Stop)
}

func (r *followedRuntime) record(t *testing.T, events ...core.Event) {
	t.Helper()
	for i := range events {
		events[i].SessionID, events[i].RunID = r.id, "run"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	record(t, r.log, events...)
}

func newFollowedRuntime(t *testing.T, address string) *followedRuntime {
	t.Helper()
	s, m, l := projectionFixture(t)
	m.Workspace = t.TempDir()
	registered, err := s.RegisterProject(t.Context(), m.Workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	project := registered.Id
	m.ProjectID, m.Account, m.AuthBackend, m.CreateID = project, "work", accounts.ProjectLocalOAuth, "create"
	m.AuthBinding = accounts.BindingID(m.ProjectID, m.Account, m.AuthBackend)
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE sessions SET manifest=? WHERE id=?", manifest, m.ID); err != nil {
		t.Fatal(err)
	}
	r := &followedRuntime{id: m.ID, project: project, log: l, address: address, root: s.root}
	r.record(t, core.Event{Kind: "state", Text: "working"})
	// A supervisor answers what it has recorded, and not while it records.
	sock := core.Socket(s.root, m.ID)
	if err = os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	live := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		_ = json.NewEncoder(w).Encode(supervisor.Replay(l.All()))
	})}
	go func() { _ = live.Serve(ln) }()
	t.Cleanup(func() { live.Close() })

	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "runtime.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if r.stack, err = lifecycle.Build(t.Context(), db, s, nil); err != nil {
		t.Fatal(err)
	}
	layer, _ := resource.Find[lifecycle.Layer](r.stack)
	if _, err = r.stack.Session().List(t.Context(), &resource.SessionListRequest{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- observeJournals(ctx, s.root, func(id string) error { return s.projectChanged(ctx, id, layer.RefreshSession, io.Discard) })
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return r
}

// manager is one whose only project is this runtime's.
func (r *followedRuntime) manager(t *testing.T, kind, owner string) *workspace.Manager {
	t.Helper()
	ip, _, _ := net.SplitHostPort(r.address)
	project := r.project
	labels := map[string]string{"devcontainer.local_folder": "/work", "cxz.owner": owner, "cxz.project": project}
	p := workspace.Project{ID: project, Workspace: "/work", Name: "work", ContainerID: "container", Network: "net", Token: "token"}
	if kind == "docker" {
		inspected, _ := json.Marshal([]any{map[string]any{"Id": p.ContainerID, "Config": map[string]any{"Labels": labels}, "State": map[string]any{"Running": true, "Status": "running"}, "NetworkSettings": map[string]any{"Networks": map[string]any{"net": map[string]string{"IPAddress": ip}}}}})
		bin := t.TempDir()
		script := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\ninspect) echo '%s' ;;\nps) echo container ;;\n*) exit 90 ;;\nesac\n", inspected)
		if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	} else {
		pod := map[string]any{"metadata": map[string]any{"labels": labels}, "status": map[string]any{"phase": "Running", "podIP": ip, "containerStatuses": []any{map[string]any{"name": "runtime", "ready": true}}}}
		cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if strings.HasSuffix(q.URL.Path, "/pods") {
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{pod}})
				return
			}
			_ = json.NewEncoder(w).Encode(pod)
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
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects", project), 0700); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteJSON(filepath.Join(root, "projects", project, "project.json"), p); err != nil {
		t.Fatal(err)
	}
	// A Docker Manager reads what the runtime keeps in its own volume.
	if err := os.MkdirAll(filepath.Join(root, "projects", project, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(r.root, filepath.Join(root, "projects", project, "state", "data")); err != nil {
		t.Fatal(err)
	}
	registry, err := sql.Open("sqlite3", filepath.Join(root, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { registry.Close() })
	m, err := workspace.New(registry, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.StateVolume = "state"
	return m
}

// What a session waits for was up to 30 seconds late on a Manager, whose only
// news of it was the periodic sweep. No sweep runs in this test: all that
// changes here can only come from the runtime saying so. See cxz#493.
func TestTheManagerFollowsWhatRuntimesSay(t *testing.T) {
	owner := strings.Repeat("0123456789ab", 2)
	for kind, ip := range map[string]string{"docker": "127.73.48.1", "kubernetes": "127.73.48.2"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("CXZ_PROJECT_ID", "")
			t.Setenv("CXZ_OWNER", owner)
			t.Setenv("CXZ_BACKEND", "")
			runtime := newFollowedRuntime(t, ip+":7348")
			runtime.start(t)
			m := runtime.manager(t, kind, owner)
			root := t.TempDir()
			db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(root, "manager.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			stack, err := lifecycle.Build(t.Context(), db, &Server{manager: m}, nil, lifecycle.Options{Manager: true})
			if err != nil {
				t.Fatal(err)
			}
			layer, _ := resource.Find[lifecycle.Layer](stack)

			// shown waits for both List and Get to say it.
			shown := func(state string, pending ...string) {
				t.Helper()
				began := time.Now()
				var last string
				if !testwait.Until(t, func() bool {
					page, err := stack.Session().List(t.Context(), &resource.SessionListRequest{})
					if err != nil {
						t.Fatal(err)
					}
					if len(page.GetItems()) != 1 {
						last = "no session"
						return false
					}
					all := true
					one, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{RuntimeId: &runtime.id}.Build(), Select: resource.SessionSelect_builder{All: &all}.Build()}.Build())
					if err != nil {
						t.Fatal(err)
					}
					for _, v := range []*resource.Session{page.GetItems()[0], one} {
						var asks []string
						for _, e := range v.GetStatus().GetPending() {
							asks = append(asks, e.GetRequestId())
						}
						last = v.GetStatus().GetState() + " " + strings.Join(asks, ",")
						if last != state+" "+strings.Join(pending, ",") {
							return false
						}
					}
					return true
				}) {
					t.Fatalf("still %q, want %s with %v", last, state, pending)
				}
				t.Logf("%s %v shown after %v", state, pending, time.Since(began).Round(time.Millisecond))
			}
			follow := func() (stop func()) {
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- m.FollowSessions(ctx, layer.SaveSessionStatus) }()
				return func() {
					cancel()
					if err := <-done; err != nil {
						t.Error(err)
					}
				}
			}
			shown("working") // the first read sweeps, once
			stop := follow()
			defer func() { stop() }()

			runtime.record(t, core.Event{Kind: "state", Text: "waiting_input"}, core.Event{Kind: "approval", RequestID: "first"})
			shown("waiting_input", "first")
			runtime.record(t, core.Event{Kind: "approval_resolved", RequestID: "first"}, core.Event{Kind: "state", Text: "working"})
			shown("working")

			runtime.record(t, core.Event{Kind: "state", Text: "waiting_input"}, core.Event{Kind: "approval", RequestID: "second"})
			shown("waiting_input", "second")
			runtime.server.Stop()
			runtime.record(t, core.Event{Kind: "approval_resolved", RequestID: "second"}, core.Event{Kind: "approval", RequestID: "third"})
			runtime.start(t)
			shown("waiting_input", "third")
			runtime.record(t, core.Event{Kind: "approval_resolved", RequestID: "third"}, core.Event{Kind: "state", Text: "idle"})
			shown("idle")

			// A Manager that comes back hears what it missed.
			stop()
			runtime.record(t, core.Event{Kind: "state", Text: "waiting_input"}, core.Event{Kind: "approval", RequestID: "fourth"})
			stop = follow()
			shown("waiting_input", "fourth")

			// A title is the Manager's: it may be one the runtime never heard of.
			if err = layer.SaveSessionStatus(t.Context(), &api.Session{Id: strings.Repeat("b", 24), State: "idle"}); err != nil {
				t.Fatal("a session that is not registered:", err)
			}
		})
	}
}
