//go:build windows

package main

import (
	"context"
	"fmt"
	"runtime"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

func newRoot(state string) *xli.Command {
	root := &xli.Command{Name: "cxz", Brief: "Remote frontend for Linux cxz daemons", Flags: append(remoteFlags(), &flg.String{Name: "state", Brief: "Local client settings and recordings directory", Default: &state}), Handler: xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
		return runRemote(versionpin.WithClient(cxzupdate.WithClient(ctx, flg.MustGet[string](c, "state")), flg.MustGet[string](c, "state")), flg.MustGet[string](c, "state"), remoteOptions{endpoint: flg.MustGet[string](c, "endpoint"), tokenFile: flg.MustGet[string](c, "token-file"), session: flg.MustGet[string](c, "session"), noEnroll: flg.MustGet[bool](c, "no-enroll")})
	})}
	plain := false
	session := &xli.Command{Name: "session", Brief: "List agent conversation sessions", Handler: onRun(func(_ context.Context, c *xli.Command) error { return c.PrintHelp(c.Writer) }), Commands: xli.Commands{sessionListCommand()}}
	root.Commands = xli.Commands{chatCommand(), session, connectionCommand(), hubCommand(), aiCommand(), mcpCommand(), skillCommand(), editCommand(), devcontainerCommand(), selfUpdateCommand(), useCommand(), selfInstallCommand(), integrationCommand(),
		{Name: "terminal-info", Brief: "Print terminal environment and palette codes", Flags: flg.Flags{&flg.Switch{Name: "plain", Brief: "Print a text report", Default: &plain}}, Handler: xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
			return tui.RunTerminalInfo(ctx, c.ReadCloser, c.Writer, true)
		})},
		{Name: "version", Brief: "Print frontend version", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error {
			_, err := fmt.Fprintf(c.Writer, "cxz %s %s/%s (remote frontend)\n", version, runtime.GOOS, runtime.GOARCH)
			return err
		})},
		xli.NewCmdCompletion(),
	}
	categorizeCommands(root)
	bindSessionCompletions(root)
	return root
}

func onRun(fn commandFunc) xli.Handler {
	return xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error { return fn(ctx, c) })
}

// There is no installation on Windows, so a command that would be about this
// machine's is about the default connection.
func withConnection(fn clientFunc) xli.Handler { return withRemote(fn) }
func hasLocalInstallation(string) bool         { return false }
func connectLocal(string) (*resourceclient.Client, func(), error) {
	return nil, nil, fmt.Errorf("there is no cxz installation on Windows; use --endpoint or a configured connection")
}
func localTUI(ctx context.Context, client api.SessionsClient, _ *xli.Command, selected string) error {
	return tui.RunSelected(ctx, client, selected)
}
