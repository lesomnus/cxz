//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostgit"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/telemetrystack"
	"github.com/lesomnus/cxz/internal/webconfig"
)

// Whatever Docker, Git, the Manager or a file of the host has to say, no topic
// hands on which file of the host it is about.
func TestNoTopicNamesAFileOfTheHostInAnError(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GH_CONFIG_DIR", home)
	const secret = "/srv/their secret/key"
	failure := errors.Join(fmt.Errorf("docker: %w", &os.PathError{Op: "open", Path: secret, Err: os.ErrPermission}), errors.New("second line of /srv/other"))
	fail := func(context.Context, string) error { return failure }
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("web.json", `{"listen":"127.0.0.1:7350","origin":"https://cxz.example","tls_cert":"none.pem","tls_key":"none.key","access_token_file":"web-token"}`)
	write("web-token", strings.Repeat("t", 32))
	write("installation.json", `{"container":"m","owner":"o","workspace_root":"/work","image":"cxz:1"}`)
	// Its projects are told, so that the copying is what fails.
	list := func(context.Context, string) ([]*api.Project, error) {
		return []*api.Project{{Id: "1", Name: "a", State: "running"}}, nil
	}
	projects := list
	copied := func() ([]error, error) { return []error{failure}, nil }
	topics := hostadmin.Topics{
		"gateway": hostGateway{root, func(context.Context, string, webconfig.Config, string) (installer.WebState, error) {
			return installer.WebState{}, failure
		}},
		"relay":   hostRelay{root, func(context.Context, string) (installer.RelayState, error) { return installer.RelayState{}, failure }, fail, fail},
		"updates": hostUpdates{root: root, command: func(context.Context, string, string) ([]byte, error) { return nil, failure }},
		"telemetry": hostTelemetry{root, func(context.Context, string, string) (telemetrystack.Look, error) {
			return telemetrystack.Look{}, failure
		}},
		"git": hostGit{root, func(ctx context.Context, root string) ([]*api.Project, error) { return projects(ctx, root) },
			func(context.Context, string, hostgit.Bundle, []*api.Project) ([]error, error) { return copied() }},
	}
	ask := func(want int, method, topic, body string) {
		t.Helper()
		status, said := askHost(t, topics, method, topic, body, nil)
		if status != want {
			t.Errorf("%s %s: %d %s", method, topic, status, said)
		}
		for _, private := range []string{"/srv", "secret", "second", root, home} {
			if strings.Contains(said, private) {
				t.Errorf("%s %s: %q in %s", method, topic, private, said)
			}
		}
		if !strings.Contains(said, "message") && !strings.Contains(said, "error") && !strings.Contains(said, "failed") {
			t.Errorf("%s %s: nothing is wrong: %s", method, topic, said)
		}
	}
	var gateway gatewayDocument
	// It names the token's file, which is there for the command that replaces it.
	askHost(t, topics, "GET", "gateway", "", &gateway)
	if strings.Contains(gateway.Error, "secret") || gateway.Error == "" {
		t.Error(gateway.Error)
	}
	ask(422, "PUT", "gateway", fmt.Sprintf(`{"listen":"0.0.0.0:7350","origin":"https://cxz.example","revision":%q}`, gateway.Revision))
	ask(500, "GET", "relay", "")
	ask(409, "POST", "relay/start", "{}")
	ask(409, "POST", "relay/stop", "{}")
	ask(500, "GET", "updates", "")
	ask(500, "PUT", "updates", `{"enabled":true}`)
	ask(200, "PUT", "telemetry", `{"retention_days":30,"queue_mib":64,"revision":"0/0"}`)
	ask(200, "POST", "git/sync", "{}")
	copied = func() ([]error, error) { return nil, failure }
	ask(500, "POST", "git/sync", "{}")
	projects = func(context.Context, string) ([]*api.Project, error) { return nil, failure }
	ask(200, "GET", "git", "")
	ask(500, "POST", "git/sync", "{}")
	projects = list
	if err := os.WriteFile(filepath.Join(home, "gitconfig"), []byte("[their secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "hosts.yml"), []byte("their: [secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ask(200, "GET", "git", "")
	ask(409, "POST", "git/sync", "{}")

	write(settings.Filename, "{second")
	write("web.json", "{second")
	ask(409, "GET", "telemetry", "")
	ask(409, "PUT", "telemetry", `{"retention_days":30,"queue_mib":64,"revision":"0/0"}`)
	ask(409, "GET", "gateway", "")
	ask(409, "PUT", "gateway", fmt.Sprintf(`{"listen":"127.0.0.1:1","origin":"http://127.0.0.1:1","revision":%q}`, gatewayRevision([]byte("{second"))))

	// Reading where it is installed asks Docker itself, which is not here.
	t.Setenv("PATH", "/srv")
	scope, err := readInstallScope(t.Context(), root, list)
	if err != nil || scope.Error == "" || strings.Contains(scope.Error, "/srv") {
		t.Error(scope.Error, err)
	}
}
