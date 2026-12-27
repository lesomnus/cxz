package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

// hubUpdateCommand has a hub's nodes update themselves. Starting that is not for
// an access token, so it is done on the hub's own host, as its administrator;
// everybody else does it in the browser. What there is to see, a token may see.
func hubUpdateCommand() *xli.Command {
	node := func() arg.Args {
		return arg.Args{&arg.String{Name: "NODE", Brief: "The node, by its name or id", Optional: true, Default: remoteDefault("")}}
	}
	config := func() *flg.String {
		return &flg.String{Name: "config", Brief: "The hub's web configuration, when it is not web.json in the state directory", Default: remoteDefault("")}
	}
	start := &xli.Command{Name: "start", Brief: "Have a node update itself, or all of them; on the hub's host",
		Synop: "Run it on the hub's own host, as its administrator. Everybody else starts updates of their nodes\nin the hub's settings. A node takes that only after cxz self-update mode --server hub there.",
		Args:  node(),
		Flags: flg.Flags{
			&flg.Switch{Name: "all", Brief: "Every node that takes updates from the hub, one at a time, until one fails", Default: remoteSwitch(false)},
			&flg.String{Name: "to", Brief: "The version: latest, @edge, @stable, or a release such as v1.2.3; never one that is not newer", Default: remoteDefault(hubupdate.Latest)},
			&flg.Switch{Name: "wait", Brief: "Wait until it is over, and fail if it did", Default: remoteSwitch(false)},
			config(),
		}, Handler: xli.OnRun(hubUpdate)}
	cancel := &xli.Command{Name: "cancel", Brief: "Take back an update that has not begun; on the hub's host", Args: node(),
		Flags: flg.Flags{
			&flg.Switch{Name: "all", Brief: "Every one that has not begun", Default: remoteSwitch(false)},
			config(),
		}, Handler: xli.OnRun(hubUpdateCancel)}
	guardHere(start)
	guardHere(cancel)
	return &xli.Command{Name: "update", Brief: "Update nodes from the hub", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error { return c.PrintHelp(c.Writer) }), Commands: xli.Commands{
		{Name: "status", Brief: "Show the version of your nodes, how each is updated and what came of it", Args: arg.Args{
			&arg.String{Name: "ORIGIN", Brief: "The hub, as https://host[:port]", Optional: true, Default: remoteDefault("")},
		}, Flags: flg.Flags{
			&flg.String{Name: "format", Brief: "Output format: table or json", Default: remoteDefault("table")},
		}, Handler: xli.OnRun(hubUpdateStatus)},
		start,
		cancel,
	}}
}

// hubAdmin is a session as the administrator of the hub whose host this is.
type hubAdmin interface {
	Updates(context.Context) ([]hubclient.NodeUpdate, error)
	Start(ctx context.Context, node string, to string) (startedUpdates, error)
	Cancel(ctx context.Context, id string) error
	Close()
}

type startedUpdates struct {
	Updates []hubclient.Update `json:"updates"`
	LeftOut []struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	} `json:"left_out"`
}

// namedNode finds a node by its name or id. Two people may call theirs the same.
func namedNode(nodes []hubclient.NodeUpdate, name string) (hubclient.NodeUpdate, error) {
	var found []hubclient.NodeUpdate
	for _, n := range nodes {
		if n.ID == name {
			return n, nil
		}
		if n.Name == strings.TrimPrefix(name, "@") {
			found = append(found, n)
		}
	}
	switch len(found) {
	case 0:
		return hubclient.NodeUpdate{}, fmt.Errorf("the hub has no node %q; see cxz hub update status", name)
	case 1:
		return found[0], nil
	}
	var ids []string
	for _, n := range found {
		ids = append(ids, n.ID+ownedBy(n))
	}
	return hubclient.NodeUpdate{}, fmt.Errorf("%d nodes are called %q; name one by its id: %s", len(found), name, strings.Join(ids, ", "))
}

func ownedBy(n hubclient.NodeUpdate) string {
	if n.Owner == nil || cmp.Or(n.Owner.Email, n.Owner.Name) == "" {
		return ""
	}
	return " of " + tsvCell(cmp.Or(n.Owner.Email, n.Owner.Name))
}

func oneOrAll(c *xli.Command) (string, bool, error) {
	name, all := arg.MustGet[string](c, "NODE"), flg.MustGet[bool](c, "all")
	if (name == "") == !all {
		return "", false, fmt.Errorf("name one node, or --all")
	}
	return name, all, nil
}

func hubUpdate(ctx context.Context, c *xli.Command, _ xli.Next) error {
	name, _, err := oneOrAll(c)
	if err != nil {
		return err
	}
	to := flg.MustGet[string](c, "to")
	if err = hubupdate.ValidTarget(to); err != nil {
		return err
	}
	hub, err := administerHub(ctx, c)
	if err != nil {
		return err
	}
	defer hub.Close()
	id := ""
	if name != "" {
		nodes, err := hub.Updates(ctx)
		if err != nil {
			return err
		}
		n, err := namedNode(nodes, name)
		if err != nil {
			return err
		}
		id = n.ID
	}
	started, err := hub.Start(ctx, id, to)
	for _, v := range started.LeftOut {
		fmt.Fprintf(c.ErrWriter, "%s is left out: %s\n", tsvCell(v.Name), tsvCell(v.Reason))
	}
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, v := range started.Updates {
		ids[v.ID] = true
	}
	if len(ids) == 1 {
		fmt.Fprintln(c.Writer, "Asked for 1 update")
	} else {
		fmt.Fprintf(c.Writer, "Asked for %d updates, one at a time until one fails\n", len(ids))
	}
	if !flg.MustGet[bool](c, "wait") {
		fmt.Fprintln(c.Writer, "See what becomes of it with cxz hub update status")
		return nil
	}
	return waitForUpdates(ctx, c.Writer, hub, ids)
}

// updatesAsked is how often the hub is asked while waiting.
var updatesAsked = 3 * time.Second

func waitForUpdates(ctx context.Context, w io.Writer, hub hubAdmin, ids map[string]bool) error {
	said := map[string]string{}
	var failed []string
	for {
		nodes, err := hub.Updates(ctx)
		if err != nil {
			return err
		}
		seen := 0
		for _, n := range nodes {
			if n.Update == nil || !ids[n.Update.ID] {
				continue
			}
			seen++
			if line := updateLine(n); said[n.ID] != line {
				said[n.ID] = line
				fmt.Fprintf(w, "%s: %s\n", tsvCell(n.Name), line)
			}
			if n.Update.Finished == nil {
				continue
			}
			delete(ids, n.Update.ID)
			if n.Update.State != hubupdate.Succeeded && n.Update.Code != hubupdate.UpToDate {
				failed = append(failed, n.Name)
			}
		}
		switch {
		case len(ids) == 0 && len(failed) > 0:
			return fmt.Errorf("not updated: %s", tsvCell(strings.Join(failed, ", ")))
		case len(ids) == 0:
			return nil
		case seen == 0:
			return errors.New("the hub does not have what was asked for any more; see cxz hub update status")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(updatesAsked):
		}
	}
}

func hubUpdateCancel(ctx context.Context, c *xli.Command, _ xli.Next) error {
	name, all, err := oneOrAll(c)
	if err != nil {
		return err
	}
	hub, err := administerHub(ctx, c)
	if err != nil {
		return err
	}
	defer hub.Close()
	nodes, err := hub.Updates(ctx)
	if err != nil {
		return err
	}
	if !all {
		n, err := namedNode(nodes, name)
		if err != nil {
			return err
		}
		if n.Update == nil || n.Update.Finished != nil {
			return fmt.Errorf("no update of %s is waiting", n.Name)
		}
		nodes = []hubclient.NodeUpdate{n}
	}
	// The last ones first, so that none begins because the one before it is gone.
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if n.Update == nil || n.Update.Finished != nil {
			continue
		}
		if err = hub.Cancel(ctx, n.Update.ID); err != nil {
			return fmt.Errorf("%s: %w", n.Name, err)
		}
		fmt.Fprintf(c.Writer, "%s: taking it back, unless it has begun\n", tsvCell(n.Name))
	}
	return nil
}

func hubUpdateStatus(ctx context.Context, c *xli.Command, _ xli.Next) error {
	format, err := listFormat(c)
	if err != nil {
		return err
	}
	state, err := hubState(c)
	if err != nil {
		return err
	}
	type row struct {
		Hub string `json:"hub"`
		hubclient.NodeUpdate
	}
	rows := []row{}
	var failed error
	logins, err := hubLogins(c, state)
	if errors.Is(err, hubclient.ErrNoLogin) && arg.MustGet[string](c, "ORIGIN") == "" {
		// On the hub's own host nobody has to have logged in.
		hub, origin, here := administeredHere(ctx, state)
		if !here {
			return err
		}
		defer hub.Close()
		nodes, err := hub.Updates(ctx)
		if err != nil {
			return err
		}
		for _, n := range nodes {
			rows = append(rows, row{origin, n})
		}
	} else if err != nil {
		return err
	}
	for _, l := range logins {
		nodes, err := l.Updates(ctx)
		// One hub that does not answer hides nothing of the others.
		failed = errors.Join(failed, err)
		for _, n := range nodes {
			rows = append(rows, row{l.Origin, n})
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
	fmt.Fprintln(w, "NAME\tSTATE\tVERSION\tUPDATES\tAVAILABLE\tLAST UPDATE")
	for _, r := range rows {
		version, mode, available := "-", "unknown", "-"
		if s := r.Status; s != nil {
			version, mode = s.Running.Named(), updatesBy(*s)
			if n := behind(*s); n > 0 {
				version += fmt.Sprintf(" (%d projects on another)", n)
			}
			if s.Available != nil {
				available = s.Available.Named()
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", tsvCell(r.Name)+ownedBy(r.NodeUpdate), r.State, tsvCell(version), mode, tsvCell(available), updateLine(r.NodeUpdate))
	}
	return errors.Join(w.Flush(), failed)
}

func behind(s hubupdate.Status) (n int) {
	for _, v := range s.Outdated {
		n += v.Projects
	}
	return n
}

// updatesBy is who updates a node, or why the hub cannot.
func updatesBy(s hubupdate.Status) string {
	switch s.Refuses {
	case hubupdate.Deployment:
		return "managed by its deployment"
	case hubupdate.TooOld:
		return "too old to be updated from the hub"
	case hubupdate.OtherHub:
		return "another hub"
	case hubupdate.Pinned:
		return "kept at " + tsvCell(s.Pin)
	case hubupdate.Unmanaged:
		return "its own build"
	case hubupdate.Held:
		return "never"
	case hubupdate.Busy:
		return "changing on its host"
	}
	switch s.Mode {
	case "self":
		return "by itself"
	case "hub":
		return "from the hub"
	case "manual":
		return "by hand"
	}
	return "unknown"
}

// updateLine is what became of a node's last update in one line.
func updateLine(n hubclient.NodeUpdate) string {
	u := n.Update
	if u == nil {
		return "-"
	}
	to := u.To
	if to == "" {
		to = u.Target
	}
	state := u.State
	switch {
	case u.State == "pending" && n.State != "attached":
		state = "waiting for the node, until " + u.Expires.Local().Format(time.DateTime)
	case u.State == "pending":
		state = "waiting for its turn"
	case u.State == hubupdate.Waiting && u.Turns == 1:
		state = "waiting for 1 turn"
	case u.State == hubupdate.Waiting && u.Turns > 1:
		state = fmt.Sprintf("waiting for %d turns", u.Turns)
	}
	line := to + " " + state
	if u.Reason != "" {
		line += ": " + u.Reason
	}
	return tsvCell(line)
}
