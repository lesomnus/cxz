package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/projectref"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionattention"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/tab"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var sessionStates = []string{"created", "starting", "idle", "working", "waiting_input", "interrupted", "stopped", "failed", "arriving", "moved"}

type sessionStateParser struct{ flg.StringParser }

func (sessionStateParser) Parse(v string) (string, error) {
	if !slices.Contains(sessionStates, v) {
		return "", fmt.Errorf("state must be one of %s", strings.Join(sessionStates, ", "))
	}
	return v, nil
}

type listFormatParser struct{ flg.StringParser }

func (listFormatParser) Parse(v string) (string, error) {
	if v != "table" && v != "json" && v != "tsv" {
		return "", fmt.Errorf("format must be table, json or tsv")
	}
	return v, nil
}

// sessionColumns are the fields of `--format tsv`, in order. Scripts cut them by
// number, so a new one goes at the end.
const sessionColumns = "session, alias, project, title, state, attention, agent, account, activity, connection, workspace"

// sessionRow is one listed session. Its JSON is the session's own with fields
// added, which is what `session ls --format json` has always printed.
type sessionRow struct {
	*api.Session
	// Ref is what `cxz chat` and the session commands take for this session.
	Ref        string `json:"ref"`
	Connection string `json:"connection,omitempty"`
	Attention  string `json:"attention,omitempty"`
	// UpdatedAt is in milliseconds, as created_at is.
	UpdatedAt int64 `json:"updated_at,omitempty"`
}

// sessionListCommand lists where connect goes when no option says otherwise.
func sessionListCommand(connect func(clientFunc) xli.Handler) *xli.Command {
	state := &flg.Multi[string, sessionStateParser]{Name: "status", Brief: "List only sessions in this state (repeatable)"}
	state.Handler = flg.OnTab[[]string](func(_ context.Context, t tab.Tab) error {
		for _, v := range sessionStates {
			t.Value(v)
		}
		return nil
	})
	// What the filter was first called. --state is the client's directory
	// everywhere else, and that one is read only before the command's name.
	old := &flg.Multi[string, sessionStateParser]{Name: "state", Brief: "Deprecated: use --status", Hidden: true}
	format := &flg.Base[string, listFormatParser]{Name: "format", Brief: "Output format: table, json or tsv (untruncated, no header)", Default: ptr("table")}
	format.Handler = flg.OnTab[string](func(_ context.Context, t tab.Tab) error {
		t.Value("table")
		t.Value("json")
		t.Value("tsv")
		return nil
	})
	c := &xli.Command{
		Name: "ls", Brief: "List sessions, the most recently active first",
		Synop: "ATTENTION names what a session waits for a person to do: approval or question.\n\n" +
			"--format tsv prints one session per line without a header, its columns separated by tabs:\n" +
			sessionColumns + ".\nThe first is what cxz chat takes:\n" +
			"  cxz chat \"$(cxz session ls --format tsv | fzf | cut -f1)\"",
		Flags: flg.Flags{
			&flg.Strings{Name: "project", Brief: "List only this project's sessions (repeatable; name, alias, path or ID)"},
			state, old,
			switchFlag("all-connections", "List every configured connection's sessions, as CONNECTION::ID"),
			format,
		},
	}
	one := connect(sessionList)
	all := onRun(sessionListAll)
	c.Handler = xli.OnRun(func(ctx context.Context, c *xli.Command, next xli.Next) error {
		if flg.MustGet[bool](c, "all-connections") {
			return all.Handle(ctx, c, next)
		}
		return one.Handle(ctx, c, next)
	})
	return c
}

func sessionList(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Named by a configured connection's name, the sessions carry it, so that
	// what is printed leads back here without the flag.
	name := ""
	if endpoint := inheritedFlag(c, "endpoint"); endpoint != "" {
		cfg, _, err := connectionSettings(c)
		if err != nil {
			return err
		}
		if _, ok := cfg.Connections.Entry(endpoint); ok {
			name = endpoint
		}
	}
	named, _ := flg.Get[[]string](c, "project")
	rows, unknown, err := listSessions(call, client, name, named)
	if err != nil {
		return err
	}
	if len(unknown) > 0 {
		return unknownProject(unknown[0])
	}
	return writeSessions(c, rows)
}

func sessionListAll(ctx context.Context, c *xli.Command) error {
	if inheritedFlag(c, "endpoint") != "" {
		return fmt.Errorf("--all-connections lists every connection; leave out --endpoint (and CXZ_ENDPOINT)")
	}
	cfg, state, err := connectionSettings(c)
	if err != nil {
		return err
	}
	if cfg.Connections == nil {
		return fmt.Errorf("no connections are configured; name them under \"connections\" with cxz edit")
	}
	named, _ := flg.Get[[]string](c, "project")
	names := cfg.Connections.Names()
	type answer struct {
		rows    []sessionRow
		unknown []string
		err     error
	}
	answers := make([]answer, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			a := &answers[i]
			a.rows, a.unknown, a.err = listConnection(ctx, state, name, cfg.Connections.Entries[name], named)
		})
	}
	wg.Wait()
	var rows []sessionRow
	var failed error
	reached := 0
	missing := map[string]int{}
	for i, a := range answers {
		if a.err != nil {
			// A machine that is off should not hide the ones that are on, and a
			// list that is short says so.
			fmt.Fprintf(c.ErrWriter, "%s was not listed: %s\n", names[i], status.Convert(a.err).Message())
			failed = a.err
			continue
		}
		reached++
		rows = append(rows, a.rows...)
		for _, p := range a.unknown {
			missing[p]++
		}
	}
	if reached == 0 {
		return fmt.Errorf("no connection answered: %s", status.Convert(failed).Message())
	}
	for _, p := range named {
		if missing[p] == reached {
			return unknownProject(p)
		}
	}
	return writeSessions(c, rows)
}

func unknownProject(name string) error {
	return fmt.Errorf("unknown project %q; use cxz project ls", name)
}

func listConnection(ctx context.Context, state, name string, entry settings.Connection, projects []string) ([]sessionRow, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	v, err := openConnection(ctx, state, name, entry, false, io.Discard)
	if err != nil {
		return nil, nil, err
	}
	defer v.Conn.Close()
	return listSessions(ctx, resourceclient.New(v.Conn), name, projects)
}

// listSessions is one installation's sessions, of the named projects where any
// are named, and which of those names mean nothing to it.
func listSessions(ctx context.Context, client api.SessionsClient, connection string, projects []string) (rows []sessionRow, unknown []string, err error) {
	wanted := map[string]bool{}
	if len(projects) > 0 {
		known, err := listProjects(ctx, client)
		if err != nil {
			return nil, nil, err
		}
		for _, name := range projects {
			p, err := projectref.Resolve(known, name)
			if status.Code(err) == codes.NotFound {
				unknown = append(unknown, name)
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("project %q: %s", name, status.Convert(err).Message())
			}
			wanted[p.Id] = true
		}
	}
	var list *api.SessionList
	var updated map[string]time.Time
	if c, ok := client.(interface {
		ListUpdated(context.Context, ...grpc.CallOption) (*api.SessionList, map[string]time.Time, error)
	}); ok {
		list, updated, err = c.ListUpdated(ctx)
	} else {
		list, err = client.List(ctx, &api.Empty{})
	}
	if err != nil {
		return nil, nil, err
	}
	for _, s := range list.Sessions {
		if len(projects) > 0 && !wanted[s.ProjectId] {
			continue
		}
		row := sessionRow{Session: s, Ref: s.Id, Connection: connection, Attention: sessionattention.Waiting(s)}
		if connection != "" {
			row.Ref = multiclient.Scope(connection, s.Id)
		}
		if at, ok := updated[s.Id]; ok {
			row.UpdatedAt = at.UnixMilli()
		}
		rows = append(rows, row)
	}
	return rows, unknown, nil
}

// listProjects asks for the registry where it can: naming a project does not
// need the state of its container.
func listProjects(ctx context.Context, client api.SessionsClient) ([]*api.Project, error) {
	var list *api.ProjectList
	var err error
	if c, ok := client.(interface {
		RegisteredProjects(context.Context) (*api.ProjectList, error)
	}); ok {
		list, err = c.RegisteredProjects(ctx)
	} else {
		list, err = client.Projects(ctx, &api.Empty{})
	}
	if err != nil {
		return nil, err
	}
	return list.Projects, nil
}

func (r sessionRow) activity() int64 { return cmp.Or(r.UpdatedAt, r.CreatedAt) }

// state is where a session that is not usable here is in being moved, and
// otherwise what it does.
func (r sessionRow) state() string {
	if r.Move == "moved" || r.Move == "arriving" {
		return r.Move
	}
	return r.State
}

func (r sessionRow) project() string { return cmp.Or(r.ProjectName, r.ProjectAlias, r.Workspace) }

func writeSessions(c *xli.Command, rows []sessionRow) error {
	states, _ := flg.Get[[]string](c, "status")
	if old, _ := flg.Get[[]string](c, "state"); len(old) > 0 {
		fmt.Fprintln(c.ErrWriter, "cxz session ls --state is deprecated; use --status")
		states = append(slices.Clone(states), old...)
	}
	if len(states) > 0 {
		rows = slices.DeleteFunc(rows, func(r sessionRow) bool { return !slices.Contains(states, r.state()) })
	}
	slices.SortStableFunc(rows, func(a, b sessionRow) int {
		return cmp.Or(cmp.Compare(b.activity(), a.activity()), cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.Ref, b.Ref))
	})
	switch outputFormat(c) {
	case "json":
		return json.NewEncoder(c.Writer).Encode(struct {
			Sessions []sessionRow `json:"sessions,omitempty"`
		}{rows})
	case "tsv":
		for _, r := range rows {
			at := ""
			if ms := r.activity(); ms > 0 {
				at = time.UnixMilli(ms).UTC().Format(time.RFC3339)
			}
			cells := []string{r.Ref, r.Alias, r.project(), r.Title, r.state(), r.Attention, r.Agent, r.Account, at, r.Connection, r.Workspace}
			for i, cell := range cells {
				cells[i] = tsvCell(cell)
			}
			if _, err := fmt.Fprintln(c.Writer, strings.Join(cells, "\t")); err != nil {
				return err
			}
		}
		return nil
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(c.Writer, "No results.")
		return err
	}
	now := time.Now()
	var cells [][]string
	for _, r := range rows {
		row := []string{r.Alias, r.Ref, r.project(), r.Title, r.Agent, r.Account, r.state(), r.Attention, age(r.activity(), now)}
		for i, cell := range row {
			row[i] = tableCell(cell)
		}
		cells = append(cells, row)
	}
	return writeTable(c.Writer, []string{"alias", "id", "project", "title", "agent", "account", "state", "attention", "active"}, cells)
}

// tsvCell is the whole value, on its own line and in its own column.
func tsvCell(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// age is how long ago something happened, in the one unit that says it.
func age(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	d := now.Sub(time.UnixMilli(ms))
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
