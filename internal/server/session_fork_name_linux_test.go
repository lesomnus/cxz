package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
)

// A Manager keeps the titles of sessions, and the one it kept for the source
// took the place of the name that was asked for. See cxz#577.
func TestForkThroughTheManagerTakesTheNameItIsGiven(t *testing.T) {
	const ip = "127.73.51.1"
	owner := strings.Repeat("0123456789ab", 2)
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_OWNER", owner)
	t.Setenv("CXZ_BACKEND", "")

	s, source := forkRuntime(t), forkSessions[0]
	registered, err := s.RegisterProject(t.Context(), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	project := registered.Id
	made, err := s.manifest(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	made.Workspace, made.ProjectID = registered.Workspace, project
	made.AuthBinding = accounts.BindingID(project, made.Account, made.AuthBackend)
	raw, _ := json.Marshal(made)
	if _, err = s.db.Exec("UPDATE sessions SET manifest=? WHERE id=?", raw, source); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DELETE FROM sessions WHERE id=?", forkSessions[1]); err != nil {
		t.Fatal(err)
	}
	open := func(path string) *sql.DB {
		t.Helper()
		db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + path + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	root := t.TempDir()
	runtime, err := lifecycle.Build(t.Context(), open(filepath.Join(root, "runtime.db")), s, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", ip+":7348")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(servingOptions(t.Context())...)
	resource.RegisterServer(g, runtime)
	go g.Serve(ln)
	t.Cleanup(g.Stop)

	p := workspace.Project{ID: project, Workspace: "/work", Name: "work", ContainerID: "container", Network: "net", Token: "token"}
	labels := map[string]string{"devcontainer.local_folder": p.Workspace, "cxz.owner": owner, "cxz.project": project}
	inspected, _ := json.Marshal([]any{map[string]any{"Id": p.ContainerID, "Config": map[string]any{"Labels": labels}, "State": map[string]any{"Running": true, "Status": "running"}, "NetworkSettings": map[string]any{"Networks": map[string]any{"net": map[string]string{"IPAddress": ip}}}}})
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\ninspect) echo '%s' ;;\nps) echo container ;;\n*) exit 90 ;;\nesac\n", inspected)
	if err = os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if err = os.MkdirAll(filepath.Join(root, "projects", project), 0700); err != nil {
		t.Fatal(err)
	}
	if err = core.WriteJSON(filepath.Join(root, "projects", project, "project.json"), p); err != nil {
		t.Fatal(err)
	}
	m, err := workspace.New(open(filepath.Join(root, "registry.db")), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	stack, err := lifecycle.Build(t.Context(), open(filepath.Join(root, "manager.db")), &Server{manager: m}, nil, lifecycle.Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	if page, err := stack.Session().List(t.Context(), &resource.SessionListRequest{}); err != nil || len(page.GetItems()) != 1 {
		t.Fatal("the Manager does not see the source", page, err)
	}

	// Every place that says the child's title says the same one.
	forked := func(client, name, want string) string {
		t.Helper()
		run, all := "run", true
		r := resource.SessionForkRequest_builder{Ref: resource.SessionRef_builder{RuntimeId: &source}.Build(), RunId: &run, ClientId: &client}
		if name != "" {
			r.Name = &name
		}
		child, err := stack.Session().Fork(t.Context(), r.Build())
		if err != nil {
			t.Fatal(err)
		}
		id := child.GetRuntimeId()
		shown, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{RuntimeId: &id}.Build(), Select: resource.SessionSelect_builder{All: &all}.Build()}.Build())
		if err != nil {
			t.Fatal(err)
		}
		swept := ""
		list, err := m.Sessions(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range list.Sessions {
			if v.Id == id {
				swept = v.Title
			}
		}
		if child.GetName() != want || shown.GetName() != want || swept != want {
			t.Fatalf("%s: forked as %q, shown as %q, kept as %q, want %q", client, child.GetName(), shown.GetName(), swept, want)
		}
		return id
	}
	forked("unkept", "", "title")
	forked("unkept-named", "First direction", "First direction")
	if _, err = m.SetSessionTitle(t.Context(), source, "Kept by the Manager"); err != nil {
		t.Fatal(err)
	}
	forked("kept", "", "Kept by the Manager")
	id := forked("named", "Second direction", "Second direction")
	if again := forked("named", "Second direction", "Second direction"); again != id {
		t.Fatal("the same request made another child", again)
	}
	if _, err = m.SetSessionTitle(t.Context(), id, "Renamed since"); err != nil {
		t.Fatal(err)
	}
	forked("named", "Second direction", "Renamed since")
}
