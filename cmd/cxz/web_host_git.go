//go:build !windows

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostgit"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
)

// hostGit is what projects take over from the host's user: Git's configuration,
// which a browser may have copied again, and the logins of gh, which it only
// sees the names of. Copying those writes credentials, which the host does.
type hostGit struct {
	root     string
	projects func(context.Context, string) ([]*api.Project, error)
	publish  func(context.Context, string, hostgit.Bundle, []*api.Project) ([]error, error)
}

type hostGitState struct {
	Git struct {
		// Files is how many there are, with those that are included.
		Files int `json:"files"`
		// Credentials are the settings that hold one, by name only. With any, a
		// browser has nothing copied.
		Credentials []string `json:"credentials,omitempty"`
		Error       string   `json:"error,omitempty"`
	} `json:"git"`
	GitHub struct {
		Hosts []installer.GitHubHost `json:"hosts"`
		Error string                 `json:"error,omitempty"`
	} `json:"github"`
	Projects []gitProject `json:"projects"`
	Error    string       `json:"error,omitempty"`
}

type gitProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Running ones get the configuration now, others when they start next.
	Running bool `json:"running"`
}

type gitSynced struct {
	// Failed is why a running project did not get it, by the project's id.
	Failed map[string]string `json:"failed"`
	Synced int               `json:"synced"`
	Later  int               `json:"later"`
}

func (h hostGit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, hostadmin.Prefix+"git") {
	case "GET ":
		hostadmin.Read(func(r *http.Request) (hostGitState, error) { return h.read(r.Context()), nil })(w, r)
	case "POST /sync":
		hostadmin.Change(64, h.sync)(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h hostGit) read(ctx context.Context) hostGitState {
	out := hostGitState{Projects: []gitProject{}}
	if b, err := hostgit.Snapshot(ctx); err != nil {
		out.Git.Error = err.Error()
	} else {
		// One of them is made here, to include the others.
		out.Git.Files, out.Git.Credentials = len(b.Files)-1, b.Credentials()
	}
	hosts, err := installer.GitHubHosts()
	if err != nil {
		out.GitHub.Error = err.Error()
	}
	out.GitHub.Hosts = append([]installer.GitHubHost{}, hosts...)
	list, err := h.projects(ctx, h.root)
	if err != nil {
		out.Error = err.Error()
	}
	for _, p := range list {
		if p.State != "foreign" {
			out.Projects = append(out.Projects, gitProject{ID: p.Id, Name: p.Name, Running: p.State == "running"})
		}
	}
	return out
}

func (h hostGit) sync(ctx context.Context, _ struct{}) (gitSynced, string, error) {
	out := gitSynced{Failed: map[string]string{}}
	b, err := hostgit.Snapshot(ctx)
	if err != nil {
		return out, "", hostadmin.Refuse(http.StatusConflict, err.Error())
	}
	if found := b.Credentials(); len(found) > 0 {
		return out, "", hostadmin.Refuse(http.StatusConflict, "the host's Git configuration holds credentials ("+strings.Join(found, ", ")+"); copy it with cxz gitconfig sync on the host")
	}
	list, err := h.projects(ctx, h.root)
	if err != nil {
		return out, "", err
	}
	var running []*api.Project
	for _, p := range list {
		switch p.State {
		case "running":
			running = append(running, p)
		case "foreign":
		default:
			out.Later++
		}
	}
	results, err := h.publish(ctx, h.root, b, running)
	if os.IsNotExist(err) {
		return out, "", hostadmin.Refuse(http.StatusConflict, "no Manager is installed by this state directory")
	}
	if err != nil {
		return out, "", err
	}
	for i, err := range results {
		if err != nil {
			out.Failed[running[i].Id] = err.Error()
		} else {
			out.Synced++
		}
	}
	return out, fmt.Sprintf("copied the Git configuration to %d of %d running projects", out.Synced, len(running)), nil
}

// projectsOnHost are those of the Manager that this host installed.
func projectsOnHost(ctx context.Context, root string) ([]*api.Project, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := server.Dial(root)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	list, err := resourceclient.New(conn).Projects(ctx, &api.Empty{})
	return list.GetProjects(), err
}
