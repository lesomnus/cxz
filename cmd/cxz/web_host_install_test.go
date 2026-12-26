//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/transport"
)

func TestInstallScopeIsWhatRuns(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	script := `#!/bin/sh
[ -n "$NO_DOCKER" ] && exit 1
printf '[{"Id":"m","Config":{"Image":"cxz:1","Labels":{"cxz.owner":"me","cxz.role":"daemon"}},"State":{"Running":true,"Status":"running"},"Mounts":[
{"Type":"volume","Destination":"/var/lib/cxz"},{"Type":"bind","Destination":"/var/run/docker.sock"},{"Type":"bind","Destination":"/home/me"},{"Type":"bind","Destination":"/cxz/host-secrets"}]}]'
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	projects := func(context.Context, string) ([]*api.Project, error) {
		return []*api.Project{{Name: "a", Workspace: "/home/me/a", State: "running"}, {Name: "b", Workspace: "/home/me/b"}, {Name: "x", Workspace: "/x", State: "foreign"}}, nil
	}
	read := func() (installScope, error) { return readInstallScope(t.Context(), root, projects) }
	if _, err := read(); err == nil {
		t.Fatal("no installation was reported as one")
	}
	save := func(v transport.Installation) {
		if err := core.WriteJSON(filepath.Join(root, "installation.json"), v); err != nil {
			t.Fatal(err)
		}
	}
	save(transport.Installation{Owner: "me", Container: "cxz-me", Image: "cxz:1", WorkspaceRoot: "/home/me"})
	v, err := read()
	if err != nil || v.WorkspaceRoot != "/home/me" || v.Image != "cxz:1" || v.State != "running" || v.Pending != nil || v.Error != "" ||
		!reflect.DeepEqual(v.Projects, []hostProject{{"a", "/home/me/a", true}, {"b", "/home/me/b", false}}) {
		t.Fatalf("%+v %v", v, err)
	}
	save(transport.Installation{Owner: "me", Container: "cxz-me", Image: "cxz:2", WorkspaceRoot: "/srv"})
	if v, err = read(); err != nil || v.WorkspaceRoot != "/home/me" || v.Image != "cxz:1" || v.Pending == nil || *v.Pending != (installRecord{"/srv", "cxz:2"}) {
		t.Fatalf("%+v %v", v, err)
	}
	projects = func(context.Context, string) ([]*api.Project, error) { return nil, errors.New("no manager") }
	if v, err = read(); err != nil || v.Error != "no manager" {
		t.Fatalf("%+v %v", v, err)
	}
	t.Setenv("NO_DOCKER", "1")
	if v, err = read(); err != nil || v.Error == "" || v.WorkspaceRoot != "/srv" || v.State != "unknown" {
		t.Fatalf("%+v %v", v, err)
	}
}
