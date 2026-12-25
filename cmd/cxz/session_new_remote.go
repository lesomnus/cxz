//go:build !windows

package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"path"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const newSessionSynop = "On another machine, with --endpoint or as CONNECTION::PROJECT, WORKSPACE is a project's name, alias or ID there, or an absolute path on that machine.\n\n" +
	"A new Claude session has a login of its own, which is done here on the terminal: open the URL it shows and paste the code back."

// remoteTarget is the connection a command goes to: its configured name, if it
// has one, and where it leads.
func remoteTarget(c *xli.Command) (name string, endpoint transport.Endpoint, err error) {
	cfg, state, err := connectionSettings(c)
	if err != nil {
		return "", transport.Endpoint{}, err
	}
	project, session := connectionNames(c)
	inProject, _ := multiclient.Split(project)
	inSession, _ := multiclient.Split(session)
	selected := cmp.Or(inProject, inSession, inheritedFlag(c, "endpoint"))
	if selected == "" && cfg.Connections != nil {
		selected = cfg.Connections.DefaultName()
	}
	if _, ok := cfg.Connections.Entry(selected); ok {
		name = selected
	}
	endpoint, err = selectedEndpoint(cfg, state, selected)
	return name, endpoint, err
}

// newRemoteSession is `session new` for an installation on another machine. It
// uses nothing of this one: neither its paths nor its host configuration.
func newRemoteSession(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	resources := client.(*resourceclient.Client)
	connection, endpoint, err := remoteTarget(c)
	if err != nil {
		return err
	}
	cfg, _, err := connectionSettings(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()

	_, workspace := multiclient.Split(arg.MustGet[string](c, "WORKSPACE"))
	if workspace == "" || workspace == "." {
		return fmt.Errorf("name a project of that machine, or an absolute path on it; list its projects with cxz project ls")
	}
	config := flg.MustGet[string](c, "config")
	if config != "" && !path.IsAbs(config) {
		return fmt.Errorf("--config is an absolute path on that machine")
	}
	project, err := resources.ResolveProject(ctx, workspace)
	switch {
	case err == nil:
		workspace = project.Id
	case status.Code(err) != codes.NotFound:
		return err
	case !path.IsAbs(workspace):
		return fmt.Errorf("no project %q on that machine; name one of cxz project ls, or an absolute path on it", workspace)
	default:
		workspace = path.Clean(workspace)
	}

	name := flg.MustGet[string](c, "account")
	account, err := resources.Account(ctx, name)
	if err != nil {
		return err
	}
	if agent := flg.MustGet[string](c, "agent"); agent != "" && agent != account.GetAgent() {
		return fmt.Errorf("agent does not match account")
	}
	backend, err := accounts.Resolve(account.GetAgent(), account.GetAuthBackend())
	if err != nil {
		return err
	}
	// Said before a container is made for a session that cannot be started.
	if backend.Info().Workflow == "session-login" {
		if endpoint.Scheme == "hub" {
			return fmt.Errorf("a new session of account %s needs a login of its own, and a hub does not carry logins for an access token; create it in the hub's web page, or over a direct connection to the machine", name)
		}
		if !canLogIn(c) {
			return fmt.Errorf("a new session of account %s needs a login of its own: a person opens a URL and pastes a code back; run the same command on a terminal (without --exit-on-error)", name)
		}
	}
	model := cmp.Or(flg.MustGet[string](c, "model"), cfg.Model(account.GetAgent()))
	request := &api.ProjectRequest{
		Workspace: workspace, Name: flg.MustGet[string](c, "name"), Alias: flg.MustGet[string](c, "alias"),
		Agent: account.GetAgent(), Model: model, Config: config, NewSession: true,
		TrustConfig: flg.MustGet[bool](c, "trust-config"), ClientId: core.ID(), Account: name,
	}
	if err := resources.CheckOpen(ctx, request); err != nil {
		return err
	}
	fmt.Fprintln(c.ErrWriter, "cxz: preparing workspace; initial image/agent downloads may take a few minutes")
	s, err := openWithProjectLogin(ctx, request, canLogIn(c), func(ctx context.Context, r *api.ProjectRequest) (*api.Session, error) {
		return resources.Open(ctx, r)
	}, func(ctx context.Context, alias, key string) error {
		// The first attempt registered the project, if it was not.
		p, err := resources.ResolveProject(ctx, workspace)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.ErrWriter, "Log in as %s (%s) for this session in %s. Each session has independent credentials.\n", alias, account.GetAgent(), tableCell(cmp.Or(p.Name, p.Alias, p.Workspace)))
		err = terminalLogin(ctx, c, func(ctx context.Context, in io.ReadCloser, out io.Writer) error {
			_, err := resources.LoginSession(ctx, accounts.SessionLogin{Project: p.Id, Account: alias, Key: key, Input: in, Output: out})
			if status.Code(err) == codes.Unimplemented {
				return fmt.Errorf("that machine's cxz cannot do this login; update it, run cxz install --recreate there, and recreate the project")
			}
			return err
		})
		if err != nil {
			dropUnstarted(context.WithoutCancel(ctx), c, resources, key)
		}
		return err
	}, c.ErrWriter)
	if err != nil {
		return err
	}
	if err := writeOutput(c, s); err != nil {
		return err
	}
	if connection != "" {
		fmt.Fprintf(c.ErrWriter, "Open it with cxz chat %s\n", multiclient.Scope(connection, cmp.Or(s.Alias, s.Id)))
	}
	return nil
}

// dropUnstarted erases the session that this command made and that never ran,
// for want of its login. The manager records it before it asks for one, and
// trying again would add another each time.
func dropUnstarted(ctx context.Context, c *xli.Command, client *resourceclient.Client, key string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := client.List(ctx, &api.Empty{})
	if err != nil {
		fmt.Fprintln(c.ErrWriter, "cxz: could not check for a session left without a login:", err)
		return
	}
	for _, s := range list.Sessions {
		if key == "" || s.CreateId != key || s.State != "failed" || s.VendorId != "" {
			continue
		}
		if _, err := client.EraseSession(ctx, &api.SessionEraseInput{SessionId: s.Id}); err != nil {
			fmt.Fprintf(c.ErrWriter, "cxz: session %s was left without a login; remove it with cxz session erase: %v\n", cmp.Or(s.Alias, s.Id), err)
		}
	}
}
