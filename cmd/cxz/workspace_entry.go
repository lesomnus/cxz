//go:build !windows

package main

import (
	"context"
	"os"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

func workspaceEntryCommands() xli.Commands {
	up := newProjectCommand("up")
	up.Brief = "Prepare workspace and print project data (no session created)"
	var flags flg.Flags
	for _, f := range up.Flags {
		if f.Info().Name != "account" && f.Info().Name != "model" {
			flags = append(flags, f)
		}
	}
	up.Flags = append(flags, formatFlag())
	// The workspace pair keeps its idiom; `cxz project remove` is the same
	// operation under the name the RPC has.
	down := &xli.Command{Name: "down", Brief: "Remove owned containers (cxz project remove); retain project, sessions, history and volumes", Args: arg.Args{projectArg("WORKSPACE", true)}, Flags: flg.Flags{formatFlag()}, Handler: withClient(workspaceEntry)}
	down.Args[0].(*arg.String).Default = ptr(".")
	return xli.Commands{up, down}
}

func workspaceReady(c *xli.Command, p *api.Project) error { return writeOutput(c, p) }

func workspaceEntry(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	path := arg.MustGet[string](c, "WORKSPACE")
	if path == "" {
		path = "."
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		var e error
		path, e = dockerx.EnginePath(path)
		if e != nil {
			return e
		}
	}
	resources := client.(*resourceclient.Client)
	p, err := resources.ResolveProject(ctx, path)
	if err != nil {
		return err
	}
	if _, err := resources.RemoveContainer(ctx, &api.ProjectRequest{Workspace: p.Id, ClientId: core.ID()}); err != nil {
		return err
	}
	return writeOutput(c, map[string]any{"project": p.Id, "status": "removed", "retained": "project, sessions, conversation history, workspace source and named volumes"})
}
