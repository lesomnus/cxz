//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostgit"
)

func TestABrowserHasTheGitConfigurationCopied(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, "gitconfig")
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GH_CONFIG_DIR", home)
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_HOST"} {
		t.Setenv(name, "")
	}
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "hosts.yml"), "github.com:\n  user: me\n  oauth_token: gho_s3cret\n  git_protocol: ssh\n")
	write(config, "[user]\n name = Me\n")
	published := 0
	topics := hostadmin.Topics{"git": hostGit{"/state",
		func(context.Context, string) ([]*api.Project, error) {
			return []*api.Project{{Id: "1", Name: "a", State: "running"}, {Id: "2", Name: "b", State: "running"}, {Id: "3", Name: "c", State: "exited"}, {Name: "x", State: "foreign"}}, nil
		},
		func(_ context.Context, root string, b hostgit.Bundle, projects []*api.Project) ([]error, error) {
			published++
			if root != "/state" || len(projects) != 2 || len(b.Files) != 2 {
				t.Error(root, projects, b.Files)
			}
			return []error{nil, errors.New("it is full")}, nil
		},
	}}
	ask := func(method, path string) (int, string) {
		w := httptest.NewRecorder()
		topics.ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+"git"+path, strings.NewReader("{}")))
		if strings.Contains(w.Body.String()+w.Header().Get(hostadmin.ChangeHeader), "s3cret") {
			t.Fatal("a credential was told:", w.Body)
		}
		return w.Code, w.Body.String() + w.Header().Get(hostadmin.ChangeHeader)
	}
	var state hostGitState
	_, said := ask("GET", "")
	if err := json.Unmarshal([]byte(said), &state); err != nil || state.Git.Files != 1 || len(state.Projects) != 3 || len(state.GitHub.Hosts) != 1 || state.GitHub.Hosts[0].User != "me" {
		t.Fatal(said, err)
	}
	if status, said := ask("POST", "/sync"); status != 200 || !strings.Contains(said, `{"failed":{"2":"it is full"},"synced":1,"later":1}`) || !strings.Contains(said, "1 of 2 running projects") {
		t.Fatal(status, said)
	}
	write(config, "[http]\n extraheader = Authorization: s3cret\n")
	if status, said := ask("POST", "/sync"); status != 409 || !strings.Contains(said, "http.extraheader") || published != 1 {
		t.Fatal(status, said, published)
	}
	if _, said := ask("GET", ""); !strings.Contains(said, `"credentials":["http.extraheader"]`) {
		t.Fatal(said)
	}
	// There is no way to have gh's credentials copied.
	if status, _ := ask("POST", "/github"); status != 404 {
		t.Fatal(status)
	}
}
