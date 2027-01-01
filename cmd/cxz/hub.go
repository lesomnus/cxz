package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

// originArg is the hub a command is about.
func originArg() *arg.String {
	return &arg.String{Name: "ORIGIN", Brief: "The hub, as https://host[:port]", Optional: true, Default: remoteDefault("")}
}

// hubCommand is this client's side of a hub: which nodes there are, and how they
// are updated. Using one is an endpoint like any other, hub://HOST/NODE, and
// signing in is [authCommand]'s.
func hubCommand() *xli.Command {
	group := &xli.Command{Name: "hub", Brief: "Use your nodes on a hub without a route to them", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error { return c.PrintHelp(c.Writer) })}
	group.Commands = xli.Commands{
		{Name: "nodes", Brief: "List your nodes on every hub signed in to, or on one", Args: arg.Args{originArg()}, Flags: flg.Flags{
			&flg.String{Name: "format", Brief: "Output format: table or json", Default: remoteDefault("table")},
		}, Handler: xli.OnRun(hubNodes)},
		hubUpdateCommand(),
	}
	return group
}

func hubState(c *xli.Command) (string, error) { return stateDirectory(c) }

// hubLogins are the login for the hub that was named, or every one.
func hubLogins(c *xli.Command, state string) ([]hubclient.Login, error) {
	named := arg.MustGet[string](c, "ORIGIN")
	all, err := hubclient.Logins(state)
	if err != nil {
		return nil, err
	}
	if named == "" {
		if len(all) == 0 {
			return nil, fmt.Errorf("%w; run cxz auth login with a hub's address", hubclient.ErrNoLogin)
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
	return nil, fmt.Errorf("%w; run cxz auth login %s", hubclient.ErrNoLogin, origin)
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
