//go:build windows

package main

import (
	"context"
	"fmt"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/xli"
)

func newRoot(state string) *xli.Command {
	return frontendRoot(state, selfInstallCommand(), integrationCommand())
}

func onRun(fn commandFunc) xli.Handler {
	return xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error { return fn(ctx, c) })
}

// There is no installation on Windows for a command to be about.
func hasLocalInstallation(string) bool { return false }
func connectLocal(string) (*resourceclient.Client, func(), error) {
	return nil, nil, fmt.Errorf("there is no cxz installation on Windows; use --endpoint or a configured connection")
}
func localTUI(ctx context.Context, client api.SessionsClient, _ *xli.Command, selected string) error {
	return tui.RunSelected(ctx, client, selected)
}
