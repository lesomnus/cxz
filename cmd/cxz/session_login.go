//go:build !windows

package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A session whose login was not completed is kept, not started, whoever made
// it and wherever it is: starting it asks again, and erasing it removes it.

// unattendedLogin refuses a new session that would need a login nobody is
// there for, before a container is made for it.
func unattendedLogin(c *xli.Command, account string, backend accounts.Backend, endpoint transport.Endpoint) error {
	if backend.Info().Workflow != "session-login" {
		return nil
	}
	if endpoint.Scheme == "hub" {
		return fmt.Errorf("a new session of account %s needs a login of its own, and a hub does not carry logins for an access token; create it in the hub's web page, or over a direct connection to the machine", account)
	}
	if !canLogIn(c) {
		return fmt.Errorf("a new session of account %s needs a login of its own: a person opens a URL and pastes a code back; run the same command on a terminal (without --exit-on-error)", account)
	}
	return nil
}

// accountLoggedIn refuses a new session of an account whose one login is
// missing, before a container is made for it. Only the Manager's plain answer
// that it is missing counts: anything else is left to the start.
func accountLoggedIn(ctx context.Context, c *xli.Command, resources *resourceclient.Client, a *resource.Account, backend accounts.Backend) error {
	if backend.Info().Workflow != "account-login" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	v, err := resources.Accounts.Status(ctx, resource.AccountRef_builder{Id: a.GetId()}.Build())
	if err != nil || v.GetState() != resource.AccountAuthStatus_STATE_LOGIN_REQUIRED {
		return nil
	}
	return accountLoginMissing(ctx, c, a.GetAlias(), a.GetAgent())
}

// accountLoginMissing says how to log in to an account where the command goes.
func accountLoginMissing(ctx context.Context, c *xli.Command, account, agent string) error {
	command := "cxz account login " + account
	if goesRemote(ctx, c) {
		name, endpoint, err := remoteTarget(c)
		if err == nil && endpoint.Scheme == "hub" {
			token := ""
			if accounts.AgentKind(agent) == accounts.Claude {
				token = "make a token with claude setup-token on a computer with a browser, and "
			}
			return fmt.Errorf("account %s is not logged in there, and a hub does not carry logins for an access token; %slog in on the account's page in the hub's web page, or over a direct connection to the machine, then run this again", account, token)
		}
		command = fmt.Sprintf("cxz --endpoint %s ai login %s", cmp.Or(name, inheritedFlag(c, "endpoint")), account)
	}
	return fmt.Errorf("account %s is not logged in; %s, then run this again", account, accounts.LoginAdvice(agent, command))
}

// leftNotStarted says what became of the session whose login was given up.
func leftNotStarted(ctx context.Context, c *xli.Command, client api.SessionsClient, key string) {
	// It is told also after Ctrl+C.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	list, err := client.List(ctx, &api.Empty{})
	if err != nil {
		return
	}
	for _, s := range list.Sessions {
		if key == "" || s.CreateId != key || s.State != "created" {
			continue
		}
		name, command := cmp.Or(s.Alias, s.Id), "cxz"
		if goesRemote(ctx, c) {
			if connection, _, err := remoteTarget(c); err == nil && connection != "" {
				name = multiclient.Scope(connection, name)
			} else {
				command += " --endpoint " + inheritedFlag(c, "endpoint")
			}
		}
		fmt.Fprintf(c.ErrWriter, "Session %s is kept, not started. Log in and start it with %s session resume %s, or remove it with %s session erase --yes %s\n", s.Alias, command, name, command, name)
	}
}

// resumeSession starts a session again. One that was left at its login, or
// whose login is gone, asks for it here.
func resumeSession(ctx context.Context, client api.SessionsClient, c *xli.Command, s *api.Session, control *api.Control) (*api.Session, error) {
	resume := func() (*api.Session, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return client.Resume(ctx, control)
	}
	out, err := resume()
	_, key, required := accounts.RequiredProjectLogin(err, "", s.CreateId)
	if account, missing := accounts.RequiredCentralLogin(err); missing {
		return nil, accountLoginMissing(ctx, c, account, s.Agent)
	}
	if err == nil || !required {
		return out, err
	}
	login, ok := client.(accounts.SessionLoginClient)
	if !ok {
		return nil, err
	}
	name := cmp.Or(s.Alias, s.Id)
	if s.Agent != "claude" {
		return nil, fmt.Errorf("session %s needs a login; on its machine, run cxz account login --session %s %s", name, name, s.Account)
	}
	if goesRemote(ctx, c) {
		if _, endpoint, e := remoteTarget(c); e == nil && endpoint.Scheme == "hub" {
			return nil, fmt.Errorf("session %s needs a login, and a hub does not carry logins for an access token; log in from the session's page in the hub's web page, or resume it over a direct connection to the machine or on it", name)
		}
	}
	if !canLogIn(c) {
		return nil, fmt.Errorf("session %s needs a login: a person opens a URL and pastes a code back; run the same command on a terminal (without --exit-on-error)", name)
	}
	fmt.Fprintf(c.ErrWriter, "Log in as %s (%s) for session %s. Each session has independent credentials.\n", s.Account, s.Agent, name)
	attended, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if err := sessionLogin(attended, c, login, s.ProjectId, s.Account, key); err != nil {
		return nil, err
	}
	control.ClientId = core.ID()
	return resume()
}

// sessionLogin runs the login of one session on this terminal.
func sessionLogin(ctx context.Context, c *xli.Command, client accounts.SessionLoginClient, project, account, key string) error {
	return terminalLogin(ctx, c, openURL, func(ctx context.Context, in io.ReadCloser, out io.Writer) error {
		_, err := client.LoginSession(ctx, accounts.SessionLogin{Project: project, Account: account, Key: key, Input: in, Output: out})
		if status.Code(err) == codes.Unimplemented {
			return fmt.Errorf("that machine's cxz cannot do this login; update it, run cxz install --recreate there, and recreate the project")
		}
		return err
	})
}
