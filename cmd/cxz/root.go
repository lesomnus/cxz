package main

import (
	"context"
	"fmt"

	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

// One line, and the address last so that a terminal can open it.
const rootHint = "Open one with cxz chat SESSION. The full-screen list is gone; what moved where: https://github.com/lesomnus/cxz/blob/main/docs/tui.md#what-moved-where"

// rootHandler is cxz without a command: the sessions `cxz session ls` lists, and
// how to open one. connect says where they are looked for.
func rootHandler(connect func(clientFunc) xli.Handler) xli.Handler {
	list := connect(sessionList)
	return xli.OnRun(func(ctx context.Context, c *xli.Command, next xli.Next) error {
		state, err := stateDirectory(c)
		if err != nil {
			return err
		}
		ctx = cxzupdate.WithClient(ctx, state)
		ctx, session := reopenedSession(ctx, flg.MustGet[string](c, "session"))
		if session != "" {
			return onRun(func(ctx context.Context, c *xli.Command) error {
				return openSession(ctx, c, session)
			}).Handle(ctx, c, next)
		}
		// Started by an older cxz that is replacing itself, this is what says the
		// replacement works; without it the old one is put back.
		cxzupdate.FrontendReady(ctx)
		if err := list.Handle(ctx, c, next); err != nil {
			return err
		}
		if onTerminal(c.Writer) && outputFormat(c) == "table" {
			fmt.Fprintln(c.ErrWriter, "\n"+rootHint)
		}
		return nil
	})
}

// reopenedSession replaces the session asked for with the one that was open in a
// cxz with a session list, when that one replaced itself with this.
func reopenedSession(ctx context.Context, session string) (context.Context, string) {
	c, ok := cxzupdate.ClientFrom(ctx)
	if !ok {
		return ctx, session
	}
	resume, _ := cxzupdate.TakeResume(c.Root)
	if resume.Session == "" {
		return ctx, session
	}
	if resume.Position >= 1 {
		ctx = tui.WithPosition(ctx, uint64(resume.Position))
	}
	return ctx, resume.Session
}
