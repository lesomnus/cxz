package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"golang.org/x/term"
)

// hubCommand is this client's side of a hub: getting in, and which nodes there
// are. Using one is an endpoint like any other, hub://HOST/NODE.
func hubCommand() *xli.Command {
	origin := func(optional bool) arg.Args {
		a := &arg.String{Name: "ORIGIN", Brief: "The hub, as https://host[:port]", Optional: optional}
		if optional {
			a.Default = remoteDefault("")
		}
		return arg.Args{a}
	}
	group := &xli.Command{Name: "hub", Brief: "Use your nodes on a hub without a route to them", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error { return c.PrintHelp(c.Writer) })}
	group.Commands = xli.Commands{
		{Name: "login", Brief: "Sign in to a hub", Synop: "At a terminal, approve a code in a browser on any device. For scripts, pass a roster API key\nissued for this app on stdin or in --token-file. Never pass the key as an argument.",
			Args: origin(false), Flags: flg.Flags{
				&flg.Switch{Name: "device", Brief: "Sign in with a device code even when stdin is redirected", Default: remoteSwitch(false)},
				&flg.String{Name: "token-file", Brief: "File holding a roster app key (rt_...), or - for stdin", Default: remoteDefault("")},
				&flg.String{Name: "hub-ca-file", Brief: "CA certificate PEM verifying a hub with a private certificate", Default: remoteDefault("")},
			}, Handler: xli.OnRun(hubLogin)},
		{Name: "nodes", Brief: "List your nodes on every hub logged in to, or on one", Args: origin(true), Flags: flg.Flags{
			&flg.String{Name: "format", Brief: "Output format: table or json", Default: remoteDefault("table")},
		}, Handler: xli.OnRun(hubNodes)},
		{Name: "logout", Brief: "Sign out of a hub on this machine", Args: origin(true), Handler: xli.OnRun(hubLogout)},
		hubUpdateCommand(),
	}
	return group
}

func hubState(c *xli.Command) (string, error) { return stateDirectory(c) }

func hubLogin(ctx context.Context, c *xli.Command, _ xli.Next) error {
	origin, err := hubclient.ParseOrigin(arg.MustGet[string](c, "ORIGIN"))
	if err != nil {
		return err
	}
	state, err := hubState(c)
	if err != nil {
		return err
	}
	login := hubclient.Login{Origin: origin}
	if file := flg.MustGet[string](c, "hub-ca-file"); file != "" {
		if login.CAFile, err = filepath.Abs(file); err != nil {
			return err
		}
	}
	if _, err = attach.VerifyWith(login.CAFile); err != nil {
		return err
	}
	file := flg.MustGet[string](c, "token-file")
	device := flg.MustGet[bool](c, "device")
	if device && file != "" {
		return errors.New("--device and --token-file cannot be used together")
	}
	in, terminal := c.ReadCloser.(*os.File)
	terminal = terminal && term.IsTerminal(int(in.Fd()))
	if !device && (file != "" || !terminal) {
		login.Token, err = appKey(c, file)
		if err != nil {
			return err
		}
	}
	nodes, err := login.SignIn(ctx, state, c.ErrWriter)
	if errors.Is(err, attach.ErrHubUntrusted) {
		if login.CAFile != "" {
			return fmt.Errorf("%w; it is not the one in --hub-ca-file %s", err, login.CAFile)
		}
		return fmt.Errorf("%w; for a private CA, give its certificate with --hub-ca-file FILE", err)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Writer, "Logged in to %s\n", origin)
	if len(nodes) == 0 {
		fmt.Fprintln(c.Writer, "You have no nodes there yet")
		return nil
	}
	fmt.Fprintf(c.Writer, "Open a node with cxz --endpoint %s\n", login.Target(nodes[0].Name))
	return nil
}

// appKey takes one line, so a terminal needs no end of file.
func appKey(c *xli.Command, path string) (string, error) {
	var token string
	if path != "" && path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		if token, err = firstLine(f); err != nil {
			return "", err
		}
	} else if f, ok := c.ReadCloser.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(c.ErrWriter, "Roster app key: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(c.ErrWriter)
		if err != nil {
			return "", err
		}
		token = string(b)
	} else {
		var err error
		if token, err = firstLine(c.ReadCloser); err != nil {
			return "", err
		}
	}
	// Whatever else was pasted is not for the hub to see.
	if token = strings.TrimSpace(token); !hubclient.IsAppKey(token) {
		return "", fmt.Errorf("a roster key issued for this app begins with %s, or use --device to sign in", attach.AccessTokenPrefix)
	}
	return token, nil
}

func firstLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 4096)).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return line, err
}

// hubLogins are the login for the hub that was named, or every one.
func hubLogins(c *xli.Command, state string) ([]hubclient.Login, error) {
	named := arg.MustGet[string](c, "ORIGIN")
	all, err := hubclient.Logins(state)
	if err != nil {
		return nil, err
	}
	if named == "" {
		if len(all) == 0 {
			return nil, fmt.Errorf("%w; run cxz hub login with a hub's address", hubclient.ErrNoLogin)
		}
		return all, nil
	}
	origin, err := hubclient.ParseOrigin(named)
	if err != nil {
		return nil, err
	}
	for _, l := range all {
		if l.Origin == origin {
			return []hubclient.Login{l}, nil
		}
	}
	return nil, fmt.Errorf("%w; run cxz hub login %s", hubclient.ErrNoLogin, origin)
}

func hubNodes(ctx context.Context, c *xli.Command, _ xli.Next) error {
	format, err := listFormat(c)
	if err != nil {
		return err
	}
	state, err := hubState(c)
	if err != nil {
		return err
	}
	logins, err := hubLogins(c, state)
	if err != nil {
		return err
	}
	type row struct {
		Hub string `json:"hub"`
		hubclient.Node
		Target string `json:"target"`
	}
	rows := []row{}
	var failed error
	for _, l := range logins {
		nodes, err := l.Nodes(ctx)
		// One hub that does not answer hides nothing of the others.
		failed = errors.Join(failed, err)
		for _, n := range nodes {
			rows = append(rows, row{l.Origin, n, l.Target(n.Name)})
		}
	}
	if format == "json" {
		return errors.Join(json.NewEncoder(c.Writer).Encode(rows), failed)
	}
	if len(rows) == 0 {
		if failed == nil {
			fmt.Fprintln(c.Writer, "No nodes. Add one in the hub's settings.")
		}
		return failed
	}
	w := tabwriter.NewWriter(c.Writer, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tLAST ATTACHED\tTARGET")
	for _, r := range rows {
		last := "-"
		if r.LastAttached != nil {
			last = r.LastAttached.Local().Format(time.DateTime)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Name, r.State, last, r.Target)
	}
	return errors.Join(w.Flush(), failed)
}

func hubLogout(ctx context.Context, c *xli.Command, _ xli.Next) error {
	state, err := hubState(c)
	if err != nil {
		return err
	}
	logins, err := hubLogins(c, state)
	if err != nil {
		return err
	}
	if len(logins) != 1 {
		return fmt.Errorf("logged in to %d hubs; name the one to log out of", len(logins))
	}
	login := logins[0]
	revoked, err := login.Logout(ctx, state)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Writer, "Signed out of %s on this machine.\n", login.Origin)
	if login.Device == nil {
		fmt.Fprintln(c.Writer, "The app key remains valid until it expires or you revoke it in roster.")
	} else if !revoked {
		fmt.Fprintln(c.ErrWriter, "The issuer did not confirm revocation. The tokens may still be valid.")
	}
	return nil
}
