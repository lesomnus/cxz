//go:build !windows

package main

import (
	"context"
	"fmt"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webconfig"
)

func serverUpdateCommand(ctx context.Context, root, action string) ([]byte, error) {
	v, e := transport.Load(root)
	if e != nil {
		return nil, e
	}
	if _, e = dockerx.Owned(ctx, v.Container, v.Owner, ""); e != nil {
		return nil, e
	}
	// Applying needs the container and owner, and this is the side that knows
	// them: the manager's own root says nothing about what runs it.
	if action == "apply" || action == "apply-force" {
		forced := "sweep"
		if action == "apply-force" {
			forced = "force"
		}
		return dockerx.Run(ctx, "exec", v.Container, "/usr/local/bin/cxz", "_rollout-apply", "/var/lib/cxz", v.Container, v.Owner, forced)
	}
	return dockerx.Run(ctx, "exec", v.Container, "/usr/local/bin/cxz", "_update-policy", "/var/lib/cxz", action)
}

// attachedHub is the hub that this installation's gateway is configured to
// attach to, "" for none.
func attachedHub(root string) (string, error) {
	c, e := webconfig.Load(webconfig.DefaultPath(root), true)
	if e != nil || c.Hub == nil {
		return "", e
	}
	return attach.ParseOrigin(c.Hub.Origin)
}

// consentedHub is the hub that somebody agrees to: the one they name, or the one
// this installation is attached to.
func consentedHub(root, named string) (string, error) {
	if named != "" {
		return attach.ParseOrigin(named)
	}
	hub, e := attachedHub(root)
	if e == nil && hub == "" {
		e = fmt.Errorf("this installation is attached to no hub; run cxz web join first, or name the hub with --hub")
	}
	return hub, e
}

func serverRetryRuntime(ctx context.Context, root, project string) ([]byte, error) {
	v, err := transport.Load(root)
	if err != nil {
		return nil, err
	}
	if _, err := dockerx.Owned(ctx, v.Container, v.Owner, ""); err != nil {
		return nil, err
	}
	return dockerx.Run(ctx, "exec", v.Container, "/usr/local/bin/cxz", "_runtime-recovery-retry", "/var/lib/cxz", project)
}
