package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
)

type versionedInstallation struct {
	resource.UnimplementedInstallationServiceServer
}

func (versionedInstallation) Version(context.Context, *resource.EngineRequest) (*resource.InstallationVersion, error) {
	return resource.InstallationVersion_builder{Version: ptrTo("source-far"), Revision: ptrTo("far-revision"), Channel: ptrTo("edge")}.Build(), nil
}

func ptrTo(v string) *string { return &v }

// connectedState is a client with a connection to an installation that answers
// what it runs.
func connectedState(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"CXZ_ENDPOINT", "CXZ_TOKEN_FILE", "CXZ_PROJECT_ID", "CXZ_BACKEND"} {
		t.Setenv(name, "")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	resource.RegisterInstallationServiceServer(g, versionedInstallation{})
	go g.Serve(l)
	t.Cleanup(g.Stop)
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "token"), []byte(strings.Repeat("t", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"connections": map[string]any{
		"far": map[string]string{"target": "tcp://" + l.Addr().String(), "token_file": "token"},
		"box": map[string]string{"target": "hub://cxz.example/box"},
	}})
	if err := os.WriteFile(settings.Path(state), body, 0600); err != nil {
		t.Fatal(err)
	}
	return state
}

// What changes the cxz that runs it is the same on Windows, where there is
// nothing else for it to be about.
func TestThisProgramIsNotAnotherMachines(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := connectedState(t)
		before, _ := os.ReadDir(state)
		for _, args := range [][]string{
			{"use"}, {"use", "@edge"}, {"use", "--unpin"},
			{"self-update"}, {"self-update", "--client-only"},
			{"self-update", "status"}, {"self-update", "check"}, {"self-update", "enable"}, {"self-update", "disable"},
			{"self-update", "check", "--server"}, {"self-update", "apply", "--server"}, {"self-update", "retry", "--server", "--project", "web"},
		} {
			for _, endpoint := range []string{"far", "box", "tcp://127.0.0.1:1"} {
				got := xlitest.Run(t, newRoot(state), append([]string{"--endpoint", endpoint}, args...)...)
				if got.Err == nil || !strings.Contains(got.Err.Error(), endpoint) || !strings.Contains(got.Err.Error(), "local://") {
					t.Errorf("%s %v: %v", endpoint, args, got.Err)
				}
			}
			t.Setenv("CXZ_ENDPOINT", "far")
			if got := xlitest.Run(t, newRoot(state), args...); got.Err == nil || !strings.Contains(got.Err.Error(), "CXZ_ENDPOINT") {
				t.Errorf("%v: %v", args, got.Err)
			}
			t.Setenv("CXZ_ENDPOINT", "")
		}
		if after, _ := os.ReadDir(state); len(after) != len(before) {
			t.Error("a refused command left something", after)
		}
		// Naming this machine undoes CXZ_ENDPOINT.
		t.Setenv("CXZ_ENDPOINT", "far")
		if got := xlitest.Run(t, newRoot(state), "--endpoint", "local://", "use"); got.Err != nil || !strings.Contains(got.Stdout, `"selection"`) {
			t.Error(got)
		}
	})
}

func TestSelfUpdateStatusAsksTheServerAnEndpointNames(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := connectedState(t)
		// Named, or the default connection where nothing is installed.
		for _, args := range [][]string{{"--endpoint", "far"}, nil} {
			if args == nil {
				body, _ := os.ReadFile(settings.Path(state))
				var v map[string]map[string]any
				_ = json.Unmarshal(body, &v)
				v["connections"]["default"] = "far"
				body, _ = json.Marshal(v)
				if err := os.WriteFile(settings.Path(state), body, 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := xlitest.Run(t, newRoot(state), append(args, "self-update", "status", "--server")...)
			var out struct {
				Channel string
				Running struct{ Revision string }
			}
			if got.Err != nil || json.Unmarshal([]byte(got.Stdout), &out) != nil || out.Channel != "edge" || out.Running.Revision != "far-revision" {
				t.Errorf("%v: %+v", args, got)
			}
		}
	})
}
