//go:build !windows

package main

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/wisp"
)

// installScope is what `cxz install` was given. A browser reads it and changes
// none of it: the root is which host directories a project may mount, and
// another image is another version of cxz.
type installScope struct {
	WorkspaceRoot string `json:"workspace_root"`
	Image         string `json:"image"`
	Container     string `json:"container"`
	State         string `json:"state"`
	// Pending is an installation that was recorded and is not what runs, such as
	// one that failed halfway.
	Pending  *installRecord `json:"pending,omitempty"`
	Projects []hostProject  `json:"projects"`
	// Error is why the container or the projects are not known.
	Error string `json:"error,omitempty"`
}

type installRecord struct {
	WorkspaceRoot string `json:"workspace_root"`
	Image         string `json:"image"`
}

type hostProject struct {
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	Running   bool   `json:"running"`
}

func readInstallScope(ctx context.Context, root string, projects func(context.Context, string) ([]*api.Project, error)) (installScope, error) {
	out := installScope{Projects: []hostProject{}, State: "unknown"}
	v, err := transport.Load(root)
	if os.IsNotExist(err) {
		return out, hostadmin.Refuse(http.StatusConflict, "no Manager is installed by this state directory")
	}
	if err != nil {
		return out, err
	}
	out.WorkspaceRoot, out.Image, out.Container = v.WorkspaceRoot, v.Image, v.Container
	c, err := dockerx.Owned(ctx, v.Container, v.Owner, "")
	if err != nil {
		out.Error = hostadmin.Plain(err)
		return out, nil
	}
	out.State, out.Image = c.State.Status, c.Config.Image
	// The host directory that it has beside its Docker and its secrets.
	for _, m := range c.Mounts {
		if m.Type == "bind" && m.Destination != "/var/run/docker.sock" && m.Destination != wisp.HostSecretsMount {
			out.WorkspaceRoot = m.Destination
		}
	}
	if out.WorkspaceRoot != v.WorkspaceRoot || out.Image != v.Image {
		out.Pending = &installRecord{v.WorkspaceRoot, v.Image}
	}
	list, err := projects(ctx, root)
	if err != nil {
		out.Error = hostadmin.Plain(err)
	}
	for _, p := range list {
		if p.State == "foreign" {
			continue // A devcontainer of something else.
		}
		out.Projects = append(out.Projects, hostProject{Name: p.Name, Workspace: p.Workspace, Running: p.State == "running"})
	}
	return out, nil
}

// hostProjects are the projects of the Manager on this host.
func hostProjects(ctx context.Context, root string) ([]*api.Project, error) {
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
