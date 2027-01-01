package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubclient"
)

// authCommand is a person's signing in to a hub and out of it. The commands are
// roster's; which hub is the argument, for each has a sign-in of its own.
func authCommand() *xli.Command {
	group := authcmd.NewCmdAuth(authOf)
	group.Brief = "Sign in to a hub, and out of it"
	group.Handler = xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error { return c.PrintHelp(c.Writer) })
	for name, brief := range map[string]string{
		"login":  "Sign in to a hub, here or in a browser, or with a token",
		"logout": "Sign out of a hub, here and where the sign-in was made",
		"status": "Show how this client is signed in to a hub, and as whom",
	} {
		c := group.Commands.Get(name)
		c.Brief = brief
		c.Args = arg.Args{originArg()}
		c.Handler = ofHub(c.Handler)
	}
	login := group.Commands.Get("login")
	login.Synop = "ORIGIN may be left out where this client is signed in to one hub. With --with-token, a roster\nAPI key issued for the hub is read from stdin: never pass one as an argument."
	login.Flags = append(login.Flags, &flg.String{Name: "hub-ca-file", Brief: "CA certificate PEM verifying a hub with a private certificate", Default: remoteDefault("")})
	return group
}

type authHubKey struct{}

// ofHub finds the hub a command is about once roster's command has read its own
// flags, and has what this client keeps of the hub follow what came of it.
func ofHub(run xli.Handler) xli.Handler {
	return xli.Handle(func(ctx context.Context, c *xli.Command, next xli.Next) error {
		var hub hubclient.Login
		err := run.Handle(context.WithValue(ctx, authHubKey{}, &hub), c, next)
		if hub.Origin == "" {
			return exiting(err)
		}
		if errors.Is(err, attach.ErrHubUntrusted) {
			if hub.CAFile != "" {
				err = fmt.Errorf("%w; it is not the one in --hub-ca-file %s", err, hub.CAFile)
			} else {
				err = fmt.Errorf("%w; for a private CA, give its certificate with --hub-ca-file FILE", err)
			}
		}
		// The context may have ended with the command: what came of it is kept.
		ctx = context.WithoutCancel(ctx)
		if c.Name == "status" && hub.Leftover() {
			fmt.Fprintf(c.ErrWriter, "Ignoring what an older cxz kept to sign in to %s. cxz auth login %s removes it once you are signed in, and so does cxz auth logout %s.\n", hub.Host(), hub.Origin, hub.Origin)
		}
		retire := func() {
			if e := hub.Retire(ctx, c.ErrWriter); e != nil {
				fmt.Fprintf(c.ErrWriter, "Warning: %s\n", e)
			}
		}
		switch {
		case !hub.Holds():
			if c.Name == "logout" {
				retire()
			}
			err = errors.Join(err, hub.Forget(ctx))
		case c.Name == "login" && (err == nil || pdcmd.ExitCode(err) == unanswered):
			signed := err == nil && hub.SignedIn()
			if err = errors.Join(err, hub.Keep(ctx)); err == nil && signed {
				// Only now that there is another, which one begun is not.
				retire()
			}
		}
		return exiting(err)
	})
}

// unanswered is what a command exits with that has no answer yet: a sign-in
// that is still to be approved, or one the hub could not be asked about. It is
// kept, and gone on with by the next command.
const unanswered = 7

func exiting(err error) error {
	if err == nil {
		return nil
	}
	return &exitError{err, pdcmd.ExitCode(err)}
}

// authOf is the hub a command names, or the only one there is.
func authOf(ctx context.Context) (*authcmd.Auth, error) {
	c := xli.From(ctx)
	state, err := stateDirectory(c)
	if err != nil {
		return nil, err
	}
	var hub hubclient.Login
	if named := arg.MustGet[string](c, "ORIGIN"); named != "" {
		origin, err := hubclient.ParseOrigin(named)
		if err != nil {
			return nil, err
		}
		if hub, err = hubclient.At(state, origin); err != nil {
			return nil, err
		}
	} else {
		all, err := hubclient.Logins(state)
		switch {
		case err != nil:
			return nil, err
		case len(all) > 1:
			return nil, &xli.UsageError{Cmd: c, Err: fmt.Errorf("ORIGIN: signed in to %d hubs; name the one this is about", len(all))}
		case len(all) == 1:
			hub = all[0]
		case c.Name == "login":
			return nil, &xli.UsageError{Cmd: c, Err: errors.New("ORIGIN: which hub, as https://host[:port]")}
		default:
			// Nobody is signed in anywhere, which the command says.
			return &authcmd.Auth{}, nil
		}
	}
	if c.Name == "login" {
		if file := flg.MustGet[string](c, "hub-ca-file"); file != "" {
			if hub.CAFile, err = filepath.Abs(file); err != nil {
				return nil, err
			}
		}
	}
	a, err := hub.Auth()
	if err == nil {
		*ctx.Value(authHubKey{}).(*hubclient.Login) = hub
	}
	return a, err
}
