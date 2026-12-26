package main

import (
	"context"
	"fmt"
	"runtime"

	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

// frontendRoot is cxz where it cannot be installed, only connect to one that
// is: the whole of the Windows client but for what has to do with the desktop,
// which is given as extra. It is compiled everywhere so that what the client
// has, and how it is spelled, can be tested without Windows.
func frontendRoot(state string, extra ...*xli.Command) *xli.Command {
	root := &xli.Command{Name: "cxz", Brief: "Remote frontend for Linux cxz daemons", Flags: append(remoteFlags(), &flg.String{Name: "state", Brief: "Local client settings and recordings directory", Default: &state}, formatFlag()), Handler: xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
		return runRemote(versionpin.WithClient(cxzupdate.WithClient(ctx, flg.MustGet[string](c, "state")), flg.MustGet[string](c, "state")), flg.MustGet[string](c, "state"), remoteOptions{endpoint: flg.MustGet[string](c, "endpoint"), tokenFile: flg.MustGet[string](c, "token-file"), session: flg.MustGet[string](c, "session"), noEnroll: flg.MustGet[bool](c, "no-enroll")})
	})}
	session := &xli.Command{Name: "session", Brief: "List agent conversation sessions", Handler: onRun(func(_ context.Context, c *xli.Command) error { return c.PrintHelp(c.Writer) }), Commands: xli.Commands{sessionListCommand(withRemote)}}
	root.Commands = xli.Commands{chatCommand(), session, connectionCommand(), hubCommand(), aiCommand(), mcpCommand(), skillCommand(), editCommand(), devcontainerCommand(), selfUpdateCommand(), useCommand(),
		{Name: "terminal-info", Brief: "Print terminal environment and palette codes", Flags: flg.Flags{switchFlag("plain", "Print a text report")}, Handler: xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
			return tui.RunTerminalInfo(ctx, c.ReadCloser, c.Writer, true)
		})},
		{Name: "version", Brief: "Print frontend version", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error {
			if outputFormat(c) == "json" {
				return writeJSON(c.Writer, map[string]string{"version": version, "platform": runtime.GOOS + "/" + runtime.GOARCH})
			}
			_, err := fmt.Fprintf(c.Writer, "cxz %s %s/%s (remote frontend)\n", version, runtime.GOOS, runtime.GOARCH)
			return err
		})},
		xli.NewCmdCompletion(),
	}
	guardHere(root.Commands.Get("self-update"))
	guardHere(root.Commands.Get("use"))
	root.Commands = append(root.Commands, extra...)
	categorizeCommands(root)
	bindSessionCompletions(root)
	return root
}
