package main

import (
	"context"
	"fmt"
	"runtime"

	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

// frontendRoot is cxz where it cannot be installed, only connect to one that
// is: the whole of the Windows client but for what has to do with the desktop,
// which is given as extra. It is compiled everywhere so that what the client
// has, and how it is spelled, can be tested without Windows.
func frontendRoot(state string, extra ...*xli.Command) *xli.Command {
	root := &xli.Command{Name: "cxz", Brief: "Remote frontend for Linux cxz daemons",
		Synop: "Without a command, cxz lists the sessions; cxz chat SESSION opens one.",
		Flags: append(remoteFlags(), &flg.String{Name: "state", Brief: "Local client settings and recordings directory", Default: &state}, formatFlag()), Handler: rootHandler(withRemote)}
	session := &xli.Command{Name: "session", Brief: "List agent conversation sessions", Handler: onRun(func(_ context.Context, c *xli.Command) error { return c.PrintHelp(c.Writer) }), Commands: xli.Commands{sessionListCommand(withRemote)}}
	account := &xli.Command{Name: "account", Brief: "Inspect agent accounts", Handler: session.Handler, Commands: xli.Commands{accountUsageCommand(withRemote)}}
	root.Commands = xli.Commands{chatCommand(), session, account, connectionCommand(), authCommand(), hubCommand(), aiCommand(), mcpCommand(), skillCommand(), editCommand(), devcontainerCommand(), selfUpdateCommand(), useCommand(),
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
	guardEdit(root.Commands.Get("edit"))
	root.Commands = append(root.Commands, extra...)
	categorizeCommands(root)
	bindSessionCompletions(root)
	return root
}
