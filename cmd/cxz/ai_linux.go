//go:build !windows

package main

import (
	"context"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/auxiliary"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"os"
	"os/exec"
)

func aiLogin(ctx context.Context, c *xli.Command, client api.SessionsClient, account string, r *api.AuxLoginInfoReply) error {
	state, e := stateDirectory(c)
	if e != nil {
		return e
	}
	install, e := transport.Load(state)
	if e != nil || install.Owner != r.Owner {
		return remoteAILogin(ctx, c, client, account, r)
	}
	args := []string{"exec", "-i", install.Container, "/cxz/tools/cxz", "--state", "/var/lib/cxz", "_auxiliary-manager-login", r.Account, r.Agent, r.Backend}
	if r.Backend == accounts.BrokeredAccessToken {
		args = []string{"exec", "-i"}
		if terminal(c) {
			// The login hides what is pasted, which it can on a terminal of its own.
			args = append(args, "-t")
		}
		args = append(args, install.Container, "/cxz/tools/cxz", "--state", "/var/lib/cxz", "_central-account-login", r.Account)
		args = append(args, centralAgentArg(r.Agent)...)
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = c.ReadCloser
	cmd.Stdout = c.Writer
	cmd.Stderr = c.ErrWriter
	return cmd.Run()
}

// remoteAILogin does the login over the connection.
func remoteAILogin(ctx context.Context, c *xli.Command, client api.SessionsClient, account string, r *api.AuxLoginInfoReply) error {
	_, endpoint, err := remoteTarget(c)
	if err != nil {
		return err
	}
	if endpoint.Scheme == "hub" {
		return fmt.Errorf("a hub does not carry logins for an access token; run cxz ai login %s over a direct connection to the machine, or on it", account)
	}
	if !canLogIn(c) {
		if r.Agent == string(accounts.Claude) && r.Backend == accounts.BrokeredAccessToken {
			return fmt.Errorf("a login needs a person to paste a token made with claude setup-token; run cxz ai login %s on a terminal", account)
		}
		return fmt.Errorf("a login needs a person to open a URL and paste a code back; run cxz ai login %s on a terminal", account)
	}
	remote, ok := client.(accounts.AuxiliaryLoginClient)
	if !ok {
		return fmt.Errorf("run cxz ai login %s on the connected Manager host", account)
	}
	intro := openURL
	if r.Agent == string(accounts.Claude) && r.Backend == accounts.BrokeredAccessToken {
		intro = ""
	}
	err = terminalLogin(ctx, c, intro, func(ctx context.Context, in io.ReadCloser, out io.Writer) error {
		return remote.LoginAuxiliary(ctx, account, in, out)
	})
	if status.Code(err) == codes.Unimplemented {
		return fmt.Errorf("that machine's cxz cannot do this login from here; update it, or run cxz ai login %s on it", account)
	}
	return err
}

func aiInternalCommands() []*xli.Command {
	makeCmd := func(name string, args arg.Args, fn commandFunc) *xli.Command {
		return &xli.Command{Name: name, Category: "Internal runtime", Args: args, Handler: onRun(fn)}
	}
	args := arg.Args{stringArg("ACCOUNT", false), stringArg("AGENT", false), stringArg("BACKEND", false)}
	profile := func(c *xli.Command) auxiliary.Profile {
		return auxiliary.Profile{Account: arg.MustGet[string](c, "ACCOUNT"), Agent: arg.MustGet[string](c, "AGENT"), Backend: arg.MustGet[string](c, "BACKEND")}
	}
	return []*xli.Command{
		makeCmd("_auxiliary-job", nil, func(ctx context.Context, c *xli.Command) error {
			return auxiliary.Serve(ctx, stateFrom(ctx), c.ReadCloser, c.Writer)
		}),
		makeCmd("_auxiliary-login", append(append(arg.Args{}, args...), stringArg("BINARY", false)), func(ctx context.Context, c *xli.Command) error {
			return auxiliary.Login(ctx, stateFrom(ctx), arg.MustGet[string](c, "BINARY"), profile(c), c.ReadCloser, c.Writer, c.ErrWriter)
		}),
		makeCmd("_auxiliary-manager-login", args, func(ctx context.Context, c *xli.Command) error {
			m := &workspace.Manager{Root: stateFrom(ctx), Owner: os.Getenv("CXZ_OWNER"), ToolsVolume: os.Getenv("CXZ_TOOLS_VOLUME"), Image: os.Getenv("CXZ_MANAGER_IMAGE")}
			return m.AuxiliaryLogin(ctx, profile(c), c.ReadCloser, c.Writer, c.ErrWriter)
		}),
	}
}
