//go:build !windows

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionalias"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

func sessionRenameCommand() *xli.Command {
	return &xli.Command{
		Name: "rename", Brief: "Change a session's alias",
		Synop:   "The alias is the short name commands take. The title in lists is another thing: cxz ai title --text TITLE SESSION.",
		Args:    arg.Args{stringArg("SESSION", false), stringArg("ALIAS", false)},
		Handler: withConnection(sessionRename),
	}
}

func sessionRename(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	alias := arg.MustGet[string](c, "ALIAS")
	if !sessionalias.Valid(alias) {
		return fmt.Errorf("%s", sessionalias.Rule)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, id := multiclient.Split(arg.MustGet[string](c, "SESSION"))
	s, err := client.(*resourceclient.Client).RenameSession(ctx, id, alias)
	if err != nil {
		return err
	}
	return writeOutput(c, s)
}

func sessionLogsCommand() *xli.Command {
	return &xli.Command{
		Name: "logs", Brief: "Show a session's diagnostics and process logs",
		Synop: "This is a bounded report made when asked for, so there is nothing to follow; the conversation as it happens is cxz session events.",
		Flags: flg.Flags{switchFlag("project", "Include the project's runtime and its other sessions")},
		Args:  arg.Args{stringArg("SESSION", false)}, Handler: withConnection(sessionLogs),
	}
}

func sessionLogs(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, id := multiclient.Split(arg.MustGet[string](c, "SESSION"))
	r, err := client.Logs(ctx, &api.LogsRequest{SessionId: id, Project: flg.MustGet[bool](c, "project")})
	if err != nil {
		return err
	}
	if outputFormat(c) == "json" {
		return writeJSON(c.Writer, r)
	}
	_, err = fmt.Fprintln(c.Writer, strings.TrimRight(plainText(r.Text), "\n"))
	return err
}

// plainText is somebody else's output without what would act on a terminal.
func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 32 && r < 0x7f || r > 0x9f {
			return r
		}
		return -1
	}, ansi.Strip(s))
}
