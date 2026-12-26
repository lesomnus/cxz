//go:build !windows

package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/modeldefault"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/tui"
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

func localTUI(ctx context.Context, client api.SessionsClient, c *xli.Command, selected string) error {
	if resources, ok := client.(*resourceclient.Client); ok && os.Getenv("CXZ_PROJECT_ID") == "" {
		var project *api.Project
		if selected != "" {
			var err error
			if project, selected, err = tui.Locate(ctx, client, selected); err != nil {
				return err
			}
		}
		return projectTUI(ctx, resources, c, project, selected, false)
	}
	return tui.RunSelected(ctx, client, selected)
}

func projectTUI(ctx context.Context, resources *resourceclient.Client, c *xli.Command, p *api.Project, selected string, trust bool) error {
	return tui.RunProject(ctx, resources, p, selected, func(ctx context.Context, projectID, alias string, input io.Reader, output, errOutput io.Writer) (*api.Session, error) {
		if err := installer.SyncHostConfig(ctx, stateFrom(ctx), errOutput); err != nil {
			return nil, err
		}
		// The project navigator owns the terminal. Provider processes use pipes; all
		// progress and authentication output stays inside its workflow view.
		oldIn, oldOut, oldErr := c.ReadCloser, c.Writer, c.ErrWriter
		c.ReadCloser = io.NopCloser(input)
		if f, ok := input.(io.ReadCloser); ok {
			c.ReadCloser = f
		}
		c.Writer, c.ErrWriter = output, errOutput
		defer func() { c.ReadCloser, c.Writer, c.ErrWriter = oldIn, oldOut, oldErr }()
		a, err := resources.Account(ctx, alias)
		if err != nil {
			return nil, err
		}
		model, err := modeldefault.For(ctx, resources, a.GetAgent())
		if err != nil {
			return nil, err
		}
		r := &api.ProjectRequest{Workspace: projectID, NewSession: true, Account: alias, Agent: a.GetAgent(), Model: model, TrustConfig: trust && p != nil && projectID == p.Id, ClientId: core.ID()}
		return openWithProjectLogin(ctx, r, true, func(ctx context.Context, r *api.ProjectRequest) (*api.Session, error) { return resources.Open(ctx, r) }, func(ctx context.Context, alias, key string) error {
			fmt.Fprintln(errOutput, "Session login required. Open the provider URL below and paste the returned code here.")
			if err := projectAccountWorkflow(ctx, resources, c, a, "login", projectID, false, key); err != nil {
				return err
			}
			fmt.Fprintln(errOutput, "Authentication completed; starting agent session…")
			return nil
		})
	}, func(ctx context.Context, projectID, alias, sessionID string, input io.Reader, output, errOutput io.Writer) error {
		oldIn, oldOut, oldErr := c.ReadCloser, c.Writer, c.ErrWriter
		c.ReadCloser = io.NopCloser(input)
		if f, ok := input.(io.ReadCloser); ok {
			c.ReadCloser = f
		}
		c.Writer, c.ErrWriter = output, errOutput
		defer func() { c.ReadCloser, c.Writer, c.ErrWriter = oldIn, oldOut, oldErr }()
		a, err := resources.Account(ctx, alias)
		if err != nil {
			return err
		}
		if sessionID != "" {
			s, err := resources.Get(ctx, &api.SessionRef{Id: sessionID})
			if err != nil {
				return err
			}
			if s.Account != alias || s.Agent != a.GetAgent() || s.ProjectId != projectID {
				return fmt.Errorf("session does not belong to this project/account")
			}
			if s.State != "stopped" && s.State != "failed" {
				return fmt.Errorf("stop this session before logging in again; its agent may be using these credentials")
			}
			return projectAccountWorkflow(ctx, resources, c, a, "login", projectID, false, s.CreateId)
		}
		return registeredAccountWorkflow(ctx, resources, c, a, "login", projectID, false)
	})
}
