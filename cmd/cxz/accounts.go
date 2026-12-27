//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/lesomnus/cxz/internal/projectid"
	"io"
	"os"
	"os/exec"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/distribution"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

func accountCommands() *xli.Command {
	parent := &xli.Command{Name: "account", Brief: "Register isolated agent authentication profiles", Handler: onRun(func(_ context.Context, c *xli.Command) error { return c.PrintHelp(c.Writer) })}
	for _, op := range []string{"add", "list", "get", "login", "status", "bindings", "unpin", "retire", "restore", "set", "logout"} {
		c := &xli.Command{Name: op, Handler: withConnection(accountCommand)}
		if op == "login" {
			c.Handler = withClient(accountCommand)
		}
		if op == "login" {
			c.Brief = "Log in to an account; for a Claude account, paste a token made with claude setup-token"
		}
		if op == "logout" {
			c.Brief = "Remove the login or token kept for an account; running sessions keep what they have until they are restarted"
		}
		if op == "set" {
			c.Brief = "Change how a Claude account logs in; its sessions follow when they next start"
			c.Flags = flg.Flags{stringFlag("auth-backend", "brokered-access-token (one token for the account) or project-local-oauth (a login for each session)", "")}
		}
		if op == "unpin" {
			c.Brief = "Forget which provider account this one logged in to, so the next login may reach a different one"
		}
		if op == "retire" {
			c.Brief = "Take an account out of use here; its sessions stay, and it can be restored"
		}
		if op == "restore" {
			c.Brief = "Put a retired account back in use"
		}
		if op != "list" {
			c.Args = arg.Args{stringArg("ACCOUNT", false)}
		}
		if op == "add" {
			c.Args = arg.Args{agentArg(), stringArg("ACCOUNT", false)}
			c.Flags = flg.Flags{stringFlag("name", "Display name (Account alias when omitted)", ""), stringFlag("auth-backend", "How it logs in: brokered-access-token (once for the account; default) or project-local-oauth (for each session)", "")}
		}
		if op == "login" || op == "status" {
			c.Flags = flg.Flags{stringFlag("project", "Project workspace (central login needs no project)", "."), stringFlag("session", "Session alias or ID for independent session login/status", "")}
		}
		parent.Commands = append(parent.Commands, c)
	}
	parent.Commands = append(parent.Commands, accountUsageCommand(withConnection))
	parent.Commands = append(parent.Commands, &xli.Command{Name: "backends", Brief: "List supported agent/auth backend mappings", Handler: onRun(func(_ context.Context, c *xli.Command) error {
		return writeOutput(c, accounts.Catalog())
	})})
	return parent
}
func accountCommand(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	resources := client.(*resourceclient.Client)
	if c.Name == "ls" && c.Parent().Name == "account" {
		after := ""
		var all []*resource.Account
		for {
			page, err := resources.Accounts.List(ctx, resource.AccountListRequest_builder{Size: 200, After: after}.Build())
			if err != nil {
				return err
			}
			all = append(all, page.GetItems()...)
			after = page.GetNext()
			if after == "" {
				return writeResource(c, resource.AccountListResponse_builder{Items: all}.Build())
			}
		}
	}
	alias := arg.MustGet[string](c, "ACCOUNT")
	if c.Name == "add" {
		a, err := resources.Accounts.Add(ctx, resource.AccountAddRequest_builder{Alias: alias, Name: flg.MustGet[string](c, "name"), Agent: arg.MustGet[string](c, "AGENT"), AuthBackend: flg.MustGet[string](c, "auth-backend")}.Build())
		if err != nil {
			return err
		}
		return writeResource(c, a)
	}
	a, err := resources.Account(ctx, alias)
	if err != nil {
		return err
	}
	if c.Name == "get" {
		return writeResource(c, a)
	}
	if c.Name == "status" && goesRemote(ctx, c) {
		if _, set := flg.Get[string](c, "project"); set || flg.MustGet[string](c, "session") != "" {
			return fmt.Errorf("the status of one session's login is only to be had on its machine; leave out --session and --project")
		}
		v, err := resources.Accounts.Status(ctx, resource.AccountRef_builder{Id: a.GetId()}.Build())
		if err != nil {
			return err
		}
		return writeResource(c, v)
	}
	if c.Name == "unpin" {
		if a.GetLoginIdentity() == "" {
			return fmt.Errorf("account %s is not pinned to a provider account yet", alias)
		}
		// Saying this out loud is the point of the command: the pin exists so
		// that reaching a different provider account has to be asked for.
		fmt.Fprintf(c.ErrWriter, "Account %s will no longer require the provider account it is logged in to; its next login pins whatever it reaches.\n", alias)
		cleared, err := resources.Accounts.Patch(ctx, resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), LoginIdentity: ptr(""), DateUpdated: a.GetDateUpdated()}.Build())
		if err != nil {
			return err
		}
		return writeResource(c, cleared)
	}
	if c.Name == "retire" || c.Name == "restore" {
		retired := c.Name == "retire"
		if a.GetRetired() == retired {
			return writeResource(c, a)
		}
		changed, err := resources.Accounts.Patch(ctx, resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), Retired: &retired, DateUpdated: a.GetDateUpdated()}.Build())
		if err != nil {
			return err
		}
		if changed.GetRetired() != retired {
			return fmt.Errorf("the Manager did not %s account %s; update it", c.Name, alias)
		}
		return writeResource(c, changed)
	}
	if c.Name == "logout" {
		v, err := resources.Accounts.Logout(ctx, resource.AccountRef_builder{Id: a.GetId()}.Build())
		if err != nil {
			return err
		}
		fmt.Fprintln(c.ErrWriter, "Removed here. Running sessions keep what they have until they are restarted, and the provider still accepts it.")
		return writeResource(c, v)
	}
	if c.Name == "set" {
		return setAccountLogin(ctx, resources, c, a)
	}
	if c.Parent().Name == "binding" {
		after := ""
		var all []*resource.AuthBinding
		for {
			page, err := resources.Bindings.List(ctx, resource.AuthBindingListRequest_builder{Filters: []*resource.AuthBindingFilter{resource.AuthBindingFilter_builder{Account: resource.AccountRef_builder{Id: a.GetId()}.Build()}.Build()}, Size: 200, After: after}.Build())
			if err != nil {
				return err
			}
			all = append(all, page.GetItems()...)
			after = page.GetNext()
			if after == "" {
				return writeResource(c, resource.AuthBindingListResponse_builder{Items: all}.Build())
			}
		}
	}
	backend, err := accounts.Resolve(a.GetAgent(), a.GetAuthBackend())
	if err != nil {
		return err
	}
	if backend.Info().Workflow == "account-login" {
		if flg.MustGet[string](c, "session") != "" {
			return fmt.Errorf("central account login/status does not accept --session")
		}
		if _, set := flg.Get[string](c, "project"); set {
			return fmt.Errorf("central account login/status does not accept --project; omit it")
		}
	}
	if id := flg.MustGet[string](c, "session"); id != "" {
		s, err := resources.Get(ctx, &api.SessionRef{Id: id})
		if err != nil {
			return err
		}
		if s.Account != a.GetAlias() || s.Agent != a.GetAgent() {
			return fmt.Errorf("session does not belong to this account/provider")
		}
		return projectAccountWorkflow(ctx, resources, c, a, c.Name, s.ProjectId, false, s.CreateId)
	}
	return registeredAccountWorkflow(ctx, resources, c, a, c.Name, flg.MustGet[string](c, "project"), true)
}

// The public alias may have changed while the login profile stayed put. Where a
// login is to happen is the Manager's to answer, which refuses it for a retired
// account; that the account has one can be looked at regardless.
func accountProfileKey(ctx context.Context, resources *resourceclient.Client, a *resource.Account, op string) (string, error) {
	if op != "login" && a.GetProfileKey() != "" {
		return a.GetProfileKey(), nil
	}
	login, err := resources.Accounts.LoginInfo(ctx, resource.AccountRef_builder{Id: a.GetId()}.Build())
	if err != nil {
		return "", err
	}
	if login.GetAccount() == "" {
		return "", fmt.Errorf("account authentication profile unavailable; update the Manager")
	}
	return login.GetAccount(), nil
}

// setAccountLogin changes how an account logs in.
func setAccountLogin(ctx context.Context, resources *resourceclient.Client, c *xli.Command, a *resource.Account) error {
	backend := flg.MustGet[string](c, "auth-backend")
	if backend == "" {
		return fmt.Errorf("say how with --auth-backend: %s or %s", accounts.BrokeredAccessToken, accounts.ProjectLocalOAuth)
	}
	if a.GetAuthBackend() == backend {
		return writeResource(c, a)
	}
	changed, err := resources.Accounts.Patch(ctx, resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), AuthBackend: &backend, DateUpdated: a.GetDateUpdated()}.Build())
	if err != nil {
		return err
	}
	if changed.GetAuthBackend() != backend {
		return fmt.Errorf("the Manager did not change account %s; update it", a.GetAlias())
	}
	if backend == accounts.ProjectLocalOAuth {
		fmt.Fprintf(c.ErrWriter, "Sessions of %s ask for a login of their own when they next start. A token kept for the account was removed here; running sessions keep it until they are restarted.\n", a.GetAlias())
	} else {
		fmt.Fprintf(c.ErrWriter, "Sessions of %s use one token from their next start. Save it with: cxz account login %s\n", a.GetAlias(), a.GetAlias())
	}
	return writeResource(c, changed)
}

func registeredAccountWorkflow(ctx context.Context, resources *resourceclient.Client, c *xli.Command, a *resource.Account, op, target string, prepare bool) error {
	backend, err := accounts.Resolve(a.GetAgent(), a.GetAuthBackend())
	if err != nil {
		return err
	}
	if backend.Info().Workflow == "account-login" {
		if op == "status" && a.GetAgent() == string(accounts.Claude) {
			v, err := resources.Accounts.Status(ctx, resource.AccountRef_builder{Id: a.GetId()}.Build())
			if err != nil {
				return err
			}
			return writeResource(c, v)
		}
		profile, err := accountProfileKey(ctx, resources, a, op)
		if err != nil {
			return err
		}
		if os.Getenv("CXZ_BACKEND") == "kubernetes" && os.Getenv("CXZ_OWNER") != "" {
			// In the manager's own pod: the central login runs right here,
			// where a Docker manager is reached with docker exec.
			self, err := os.Executable()
			if err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, self, "--state", stateFrom(ctx), "_central-account-"+op, profile)
			cmd.Args = append(cmd.Args, centralAgentArg(a.GetAgent())...)
			cmd.Stdin = c.ReadCloser
			cmd.Stdout = c.Writer
			cmd.Stderr = c.ErrWriter
			return runAccountProcess(cmd, c, a, op)
		}
		install, err := transport.Load(stateFrom(ctx))
		if err != nil {
			return err
		}
		args := []string{"exec", "-i"}
		if terminal(c) {
			args = append(args, "-t")
		}
		args = append(args, install.Container, "/cxz/tools/cxz", "--state", "/var/lib/cxz", "_central-account-"+op, profile)
		args = append(args, centralAgentArg(a.GetAgent())...)
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Stdin = c.ReadCloser
		cmd.Stdout = c.Writer
		cmd.Stderr = c.ErrWriter
		return runAccountProcess(cmd, c, a, op)
	}
	if backend.Info().Workflow != "session-login" || backend.Info().Scope != "project" {
		return fmt.Errorf("unsupported auth workflow: %s", backend.Info().Workflow)
	}
	return projectAccountWorkflow(ctx, resources, c, a, op, target, prepare)
}

func projectAccountWorkflow(ctx context.Context, resources *resourceclient.Client, c *xli.Command, a *resource.Account, op, target string, prepare bool, creationKeys ...string) error {
	creationKey := ""
	if len(creationKeys) > 0 {
		creationKey = creationKeys[0]
	}
	if creationKey == "" {
		return fmt.Errorf("each session needs its own login: create a session with cxz session new, or use cxz account %s --session <session> %s", op, a.GetAlias())
	}
	backend, err := accounts.Resolve(a.GetAgent(), a.GetAuthBackend())
	if err != nil {
		return err
	}
	if backend.Info().Workflow != "session-login" || backend.Info().Scope != "project" {
		return fmt.Errorf("account does not use project login")
	}
	profile, err := accountProfileKey(ctx, resources, a, op)
	if err != nil {
		return err
	}
	// Account registration is global; OAuth grants belong to one project and
	// profile. Never fan out rotating refresh tokens (architecture §4.2).
	install, err := transport.Load(stateFrom(ctx))
	if err != nil {
		return fmt.Errorf("account login/status requires cxz install: %w", err)
	}
	if st, e := os.Stat(target); e == nil && st.IsDir() {
		target, err = dockerx.EnginePath(target)
		if err != nil {
			return err
		}
	}
	if op == "login" && prepare {
		if _, err = resources.Open(ctx, &api.ProjectRequest{Workspace: target, Agent: a.GetAgent(), PrepareOnly: true, ClientId: core.ID()}); err != nil {
			return err
		}
	}
	p, err := resources.ResolveProject(ctx, target)
	if err != nil {
		return err
	}
	if p.State != "running" {
		return fmt.Errorf("project is not running; use cxz project up first")
	}
	if _, err = dockerx.Owned(ctx, p.ContainerId, install.Owner, p.Id); err != nil {
		return err
	}
	if op == "login" {
		list, err := resources.List(ctx, &api.Empty{})
		if err != nil {
			return err
		}
		for _, s := range list.Sessions {
			if s.ProjectId == p.Id && s.CreateId == creationKey && (s.State == "idle" || s.State == "working" || s.State == "waiting_input" || s.State == "starting") {
				return fmt.Errorf("stop session %s before logging in this account again", s.Id)
			}
		}
		fmt.Fprintf(c.ErrWriter, "Log in as %s (%s) for this session in %s. Each session has independent credentials.\n", a.GetAlias(), a.GetAgent(), p.Alias)
	}
	var binding *resource.AuthBinding
	if op == "login" {
		binding, err = resources.Bind(ctx, p.Id, a.GetAlias())
	} else {
		spec, e := backend.Binding(p.Id, profile)
		if e != nil {
			return e
		}
		id := spec.ID
		binding, err = resources.Bindings.Get(ctx, resource.AuthBindingGetRequest_builder{Ref: resource.AuthBindingRef_builder{BindingId: &id}.Build(), Select: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build())
	}
	if err != nil {
		return err
	}
	if op == "login" {
		fmt.Fprintf(c.ErrWriter, "Authentication backend: %s; binding: %s\n", binding.GetAuthBackend(), binding.GetBindingId())
	}
	args := []string{"exec", "-i"}
	if terminal(c) {
		args = append(args, "-t")
	}
	args = append(args, "--user", p.RemoteUser, p.ContainerId, "/cxz/tools/cxz", "--state", "/cxz/state/data", "_account-"+op, "--session-key", creationKey, profile, a.GetAgent(), a.GetAuthBackend())
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = c.ReadCloser
	cmd.Stdout = c.Writer
	if !prepare {
		cmd.Stdout = c.ErrWriter
	} // Inline login must not contaminate session JSON.
	cmd.Stderr = c.ErrWriter
	return runAccountProcess(cmd, c, a, op)
}

func runAccountProcess(cmd *exec.Cmd, c *xli.Command, a *resource.Account, op string) error {
	if op != "status" {
		return cmd.Run()
	}
	cmd.Stdout = io.Discard
	if err := cmd.Run(); err != nil {
		return err
	}
	return writeOutput(c, map[string]any{"account": a.GetAlias(), "agent": a.GetAgent(), "auth_backend": a.GetAuthBackend(), "credential_present": true, "vendor_verified": false})
}

// centralAgentArg names the agent of a central login. Codex goes unnamed, as a
// Manager of before knows no other.
func centralAgentArg(agent string) []string {
	if agent == string(accounts.Codex) {
		return nil
	}
	return []string{agent}
}

func accountInternalCommands() []*xli.Command {
	var out []*xli.Command
	for _, op := range []string{"login", "status"} {
		out = append(out, &xli.Command{Name: "_central-account-" + op, Category: "Internal runtime", Args: arg.Args{stringArg("ACCOUNT", false), &arg.String{Name: "AGENT", Optional: true, Default: ptr(string(accounts.Codex))}}, Handler: onRun(func(ctx context.Context, c *xli.Command) error {
			if os.Getenv("CXZ_OWNER") == "" {
				return fmt.Errorf("central authentication requires manager")
			}
			alias := arg.MustGet[string](c, "ACCOUNT")
			agent := arg.MustGet[string](c, "AGENT")
			if err := accounts.Validate(alias, agent); err != nil {
				return err
			}
			if c.Name == "_central-account-status" {
				_, err := accounts.CentralToken(stateFrom(ctx), agent, alias)
				if err == nil {
					fmt.Fprintln(c.Writer, "Central login present; tokens are supplied only to connected projects.")
				}
				return err
			}
			request := accounts.LoginRequest{Root: stateFrom(ctx), Account: alias, Env: os.Environ(), Input: c.ReadCloser, Output: c.Writer, Error: c.ErrWriter}
			if agent != string(accounts.Codex) {
				return accounts.CentralLogin(ctx, agent, request)
			}
			bin, err := distribution.Ensure(ctx, "/cxz/tools", "codex", "", true)
			if err != nil {
				return err
			}
			request.Binary = bin
			fmt.Fprintln(c.ErrWriter, "Log in to the selected Codex account. This login is shared by its authorized projects.")
			return accounts.CentralLogin(ctx, agent, request)
		})})
	}
	out = append(out, &xli.Command{Name: "_account-bind", Category: "Internal runtime", Handler: onRun(func(ctx context.Context, c *xli.Command) error {
		var g accounts.Grant
		if err := json.NewDecoder(io.LimitReader(c.ReadCloser, 16384)).Decode(&g); err != nil {
			return fmt.Errorf("invalid account connection")
		}
		r, err := workspace.LoadRuntime(stateFrom(ctx))
		if err != nil {
			return err
		}
		if !projectid.Same(r.ProjectID, g.Project) {
			return fmt.Errorf("account connection project mismatch")
		}
		return accounts.InstallGrant(stateFrom(ctx), g)
	})})
	for _, op := range []string{"login", "import", "status"} {
		c := &xli.Command{Name: "_account-" + op, Category: "Internal runtime", Flags: flg.Flags{stringFlag("session-key", "Session creation key", "")}, Args: arg.Args{stringArg("ACCOUNT", false), stringArg("AGENT", false), &arg.String{Name: "BACKEND", Optional: true, Default: ptr(accounts.ProjectLocalOAuth)}}, Handler: onRun(func(ctx context.Context, c *xli.Command) error {
			alias, agent := arg.MustGet[string](c, "ACCOUNT"), arg.MustGet[string](c, "AGENT")
			if err := accounts.Validate(alias, agent); err != nil {
				return err
			}
			backend, err := accounts.Resolve(agent, arg.MustGet[string](c, "BACKEND"))
			if err != nil {
				return err
			}
			root := stateFrom(ctx)
			if key := flg.MustGet[string](c, "session-key"); key != "" {
				root = accounts.SessionRoot(root, key)
			}
			if c.Name == "_account-status" {
				err := backend.Check(root, alias)
				if err != nil {
					return err
				}
				fmt.Fprintln(c.Writer, "Credential file present; vendor validity is checked when the agent connects.")
				return nil
			}
			if c.Name == "_account-import" {
				b, err := io.ReadAll(io.LimitReader(c.ReadCloser, 1024*1024+1))
				if err != nil {
					return err
				}
				if len(b) > 1024*1024 {
					return fmt.Errorf("credential transfer too large")
				}
				return accounts.Install(root, alias, agent, b)
			}
			r, err := workspace.LoadRuntime(stateFrom(ctx))
			if err != nil {
				return err
			}
			bin := r.Claude
			if accounts.AgentKind(agent) == accounts.Codex {
				bin = r.Codex
			}
			return backend.Login(ctx, accounts.LoginRequest{Root: root, Account: alias, Workspace: r.Workspace, Binary: bin, Env: os.Environ(), Input: c.ReadCloser, Output: c.Writer, Error: c.ErrWriter})
		})}
		out = append(out, c)
	}
	return out
}
