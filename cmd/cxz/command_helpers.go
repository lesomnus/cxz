package main

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

func ptr[T any](v T) *T { return &v }

type commandFunc func(context.Context, *xli.Command) error
type clientFunc func(context.Context, api.SessionsClient, *xli.Command) error

func stringArg(name string, optional bool) *arg.String {
	a := &arg.String{Name: name, Optional: optional}
	if optional {
		a.Default = ptr("")
	}
	return a
}
func stringFlag(name, brief, value string) *flg.String {
	return &flg.String{Name: name, Brief: brief, Default: ptr(value)}
}
func switchFlag(name, brief string) *flg.Switch {
	return &flg.Switch{Name: name, Brief: brief, Default: ptr(false)}
}

// connectionNames are the arguments that CONNECTION:: may stand in front of.
func connectionNames(c *xli.Command) (project, session string) {
	for _, name := range []string{"PROJECT", "WORKSPACE"} {
		if c.Args.Get(name) != nil {
			project = arg.MustGet[string](c, name)
		}
	}
	if c.Args.Get("SESSION") != nil {
		session = arg.MustGet[string](c, "SESSION")
	}
	return project, session
}

// withRemote runs a command on the connection that --endpoint or
// CONNECTION::SESSION (or ::PROJECT) names, or on the default one.
func withRemote(fn clientFunc) xli.Handler {
	return onRun(func(ctx context.Context, c *xli.Command) error {
		project, session := connectionNames(c)
		client, closeClient, err := configConnect(ctx, c, &project, &session)
		if err != nil {
			return err
		}
		defer closeClient()
		return fn(ctx, client, c)
	})
}
