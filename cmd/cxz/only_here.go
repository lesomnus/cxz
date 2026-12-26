package main

import (
	"context"
	"fmt"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

// onlyHere refuses a command that is about this machine when --endpoint names
// another. Somebody who names one is not to have it done here instead.
func onlyHere(c *xli.Command, cfg settings.Config, root string) error {
	name := inheritedFlag(c, "endpoint")
	if name == "" {
		return nil
	}
	endpoint, err := selectedEndpoint(cfg, root, name)
	switch {
	case err != nil:
		return fmt.Errorf("--endpoint %s: %w", name, err)
	case endpoint.Scheme == "local":
		return nil
	}
	path := commandPath(c)
	if ofThisProgram(c) {
		instead := ""
		if path == "self-update status" {
			instead = "; add --server to ask what runs there"
		}
		return fmt.Errorf("cxz %s is about the cxz on this machine, and --endpoint (or CXZ_ENDPOINT) names %s; run it on that machine, or for this one add --endpoint local://%s", path, name, instead)
	}
	instead := ""
	if path == "account login" {
		instead = "; for an account with one login of its own use cxz --endpoint " + name + " ai login ACCOUNT, and for one with a login for each session cxz --endpoint " + name + " session resume SESSION"
		if endpoint.Scheme == "hub" {
			instead = ""
		}
	}
	if endpoint.Scheme == "hub" {
		return fmt.Errorf("cxz %s is not available through a hub; run it on the machine%s", path, instead)
	}
	return fmt.Errorf("cxz %s only works on this machine's installation, and --endpoint (or CXZ_ENDPOINT) names %s; run it on that machine, or leave the endpoint out%s", path, name, instead)
}

// ofThisProgram is whether a command changes the cxz that runs it, which there
// is one of also where there is no installation.
func ofThisProgram(c *xli.Command) bool {
	for ; c.HasParent(); c = c.Parent() {
		if !c.Parent().HasParent() {
			return c.Name == "self-update" || c.Name == "use"
		}
	}
	return false
}

// asksThere is whether `self-update status --server` is about another machine's
// manager, which can be asked for what it runs.
func asksThere(c *xli.Command) bool {
	if commandPath(c) != "self-update status" || !flg.MustGet[bool](c, "server") {
		return false
	}
	cfg, root, err := connectionSettings(c)
	if name := inheritedFlag(c, "endpoint"); name != "" {
		endpoint, e := selectedEndpoint(cfg, root, name)
		return e == nil && endpoint.Scheme != "local"
	}
	return err == nil && cfg.Connections != nil && !hasLocalInstallation(root)
}

// serverVersion is what a manager on another machine says of itself. What it
// tried last and what it waits for are in files on that machine.
func serverVersion(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	v, err := client.(*resourceclient.Client).GetInstallationVersion(ctx, &api.Empty{})
	if err != nil {
		return err
	}
	out := map[string]any{"channel": v.Channel, "running": map[string]string{"version": v.Version, "revision": v.Revision}}
	if v.Pin != "" {
		out["pin"] = v.Pin
	}
	if v.Error != "" {
		out["error"] = v.Error
	}
	fmt.Fprintln(c.ErrWriter, "Its rollouts are shown by the same command on that machine.")
	return writeJSON(c.Writer, out)
}

// guardHere is [onlyHere] for commands without a client.
func guardHere(c *xli.Command) {
	if c.Handler != nil {
		c.Handler = xli.Chain(xli.OnRun(func(ctx context.Context, c *xli.Command, next xli.Next) error {
			root, err := stateDirectory(c)
			if err != nil {
				return err
			}
			if asksThere(c) {
				return next(ctx)
			}
			// Settings that cannot be read are the command's to report.
			cfg, _ := settings.Load(root)
			if err := onlyHere(c, cfg, root); err != nil {
				return err
			}
			return next(ctx)
		}), c.Handler)
	}
	for _, sub := range c.Commands {
		guardHere(sub)
	}
}

// guardEdit leaves out `cxz edit` itself, which edits what connections there are,
// too.
func guardEdit(c *xli.Command) {
	for _, sub := range c.Commands {
		guardHere(sub)
	}
}

func commandPath(c *xli.Command) string {
	if c.HasParent() && c.Parent().HasParent() {
		return commandPath(c.Parent()) + " " + c.Name
	}
	return c.Name
}
