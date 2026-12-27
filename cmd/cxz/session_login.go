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
	"github.com/lesomnus/cxz/internal/transport"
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
	if err == nil || !required {
		return out, err
	}
	login, ok := client.(accounts.SessionLoginClient)
	if !ok {
		return nil, err
	}
	name := cmp.Or(s.Alias, s.Id)
	if s.Agent != "claude" {
		return nil, fmt.Errorf("session %s needs a login; on its machine, run cxz account login --session %s %s: %w", name, name, s.Account, err)
	}
	if goesRemote(ctx, c) {
		if _, endpoint, e := remoteTarget(c); e == nil && endpoint.Scheme == "hub" {
			return nil, fmt.Errorf("session %s needs a login, and a hub does not carry logins for an access token; do it over a direct connection or on the machine: %w", name, err)
		}
	}
	if !canLogIn(c) {
		return nil, fmt.Errorf("session %s needs a login: a person opens a URL and pastes a code back; run cxz session resume on a terminal (without --exit-on-error): %w", name, err)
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
