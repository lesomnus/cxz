//go:build !windows

package main

import (
	"context"
	"errors"
	"github.com/lesomnus/cxz/internal/versionpin"
	"os"

	"github.com/charmbracelet/x/term"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/status"
)

func exitOnError(c *xli.Command) bool {
	for c != nil {
		if value, _ := flg.Get[bool](c, "exit-on-error"); value {
			return true
		}
		if !c.HasParent() {
			break
		}
		c = c.Parent()
	}
	return false
}
func interactiveErrors(c *xli.Command) bool {
	if c.HasParent() || exitOnError(c) || !terminal(c) {
		return false
	}
	// A list that cannot be printed is an ordinary command's failure.
	if session, _ := flg.Get[string](c, "session"); session == "" {
		return false
	}
	if format, _ := flg.Get[string](c, "format"); format == "json" {
		return false
	}
	output, ok := c.ErrWriter.(*os.File)
	return ok && term.IsTerminal(output.Fd())
}
func handleCommandError(ctx context.Context, c *xli.Command, err error) error {
	var pinned *versionpin.Restart
	if errors.As(err, &pinned) {
		return err
	}
	var restart *cxzupdate.Restart
	if errors.As(err, &restart) {
		return err
	}
	var shown *displayedError
	if err == nil || errors.As(err, &shown) || ctx.Err() != nil || !interactiveErrors(c) {
		return err
	}
	_, displayErr := tui.InlineError(ctx, c.ReadCloser, c.ErrWriter, status.Convert(err).Message(), false)
	if displayErr != nil {
		return err
	}
	return &displayedError{err}
}
func withConfigTrust[T any](ctx context.Context, r *api.ProjectRequest, interactive bool,
	open func(context.Context, *api.ProjectRequest) (T, error),
	confirm func(context.Context, error) (bool, error),
) (T, error) {
	var zero T
	s, err := open(ctx, r)
	if err == nil || r.TrustConfig || !interactive || !configtrust.IsRequired(err) {
		return s, err
	}
	yes, promptErr := confirm(ctx, err)
	if promptErr != nil {
		return zero, promptErr
	}
	if !yes {
		return zero, &displayedError{err}
	}
	r.TrustConfig = true
	return open(ctx, r)
}
func trustPrompt(c *xli.Command) func(context.Context, error) (bool, error) {
	return func(ctx context.Context, err error) (bool, error) {
		return tui.InlineError(ctx, c.ReadCloser, c.ErrWriter, status.Convert(err).Message(), true)
	}
}

func bindErrorFlags(c *xli.Command) {
	if c.Flags.Get("exit-on-error") == nil {
		c.Flags = append(c.Flags, &flg.Switch{Name: "exit-on-error", Alias: 'x', Brief: "Return errors immediately without interactive error recovery", Default: ptr(false)})
	}
	for _, child := range c.Commands {
		bindErrorFlags(child)
	}
}
