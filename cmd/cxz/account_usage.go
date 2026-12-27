package main

import (
	"cmp"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accountusage"
	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/tab"
	"google.golang.org/grpc/status"
)

const (
	// The period ConversationStats has when none is named, and its longest.
	usagePeriod    = 30 * 24 * time.Hour
	maxUsagePeriod = 366 * 24 * time.Hour
	usageTimeout   = 45 * time.Second
)

// usageColumns are the fields of `--format tsv`, in order, as [sessionColumns].
const usageColumns = "account, name, agent, nodes, counted, of, input, output, cache_read, cache_write, turns, cost, kept_at_hub, id"

// accountUsageCommand asks where connect goes when no option says otherwise.
func accountUsageCommand(connect func(clientFunc) xli.Handler) *xli.Command {
	format := &flg.Base[string, listFormatParser]{Name: "format", Brief: "Output format: table, json (with days) or tsv (untruncated, no header)", Default: ptr("table")}
	format.Handler = flg.OnTab[string](func(_ context.Context, t tab.Tab) error {
		t.Value("table")
		t.Value("json")
		t.Value("tsv")
		return nil
	})
	c := &xli.Command{
		Name: "usage", Brief: "Show what each account used, over one installation or all of them",
		Synop: "With --all-connections an account that a hub keeps is one row over all of its nodes. Any other is\nits node's own, and is not added to another of the same name.\n\n" +
			"--from and --to take a day (YYYY-MM-DD, UTC), an instant (RFC3339) or an age such as 14d. --to is\nnot itself included. Without them it is the last 30 days; the longest period is 366 days.\n\n" +
			"--format tsv prints one account per line without a header, its columns separated by tabs:\n" + usageColumns + ".",
		Flags: flg.Flags{
			switchFlag("all-connections", "Add up every configured connection"),
			stringFlag("from", "Beginning of the period (30 days before its end)", ""),
			stringFlag("to", "End of the period (now)", ""),
			format,
		},
	}
	one := connect(accountUsage)
	all := onRun(accountUsageAll)
	c.Handler = xli.OnRun(func(ctx context.Context, c *xli.Command, next xli.Next) error {
		if flg.MustGet[bool](c, "all-connections") {
			return all.Handle(ctx, c, next)
		}
		return one.Handle(ctx, c, next)
	})
	return c
}

func usageRange(c *xli.Command, now time.Time) (from, to time.Time, err error) {
	if to, err = parseWhen(flg.MustGet[string](c, "to"), now); err != nil {
		return from, to, fmt.Errorf("--to: %w", err)
	}
	if to.IsZero() {
		to = now
	}
	if from, err = parseWhen(flg.MustGet[string](c, "from"), now); err != nil {
		return from, to, fmt.Errorf("--from: %w", err)
	}
	if from.IsZero() {
		from = to.Add(-usagePeriod)
	}
	if from.UnixMilli() <= 0 || !from.Before(to) || to.Sub(from) > maxUsagePeriod {
		return from, to, fmt.Errorf("--from has to be before --to, and at most 366 days")
	}
	return from, to, nil
}

func accountUsage(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	from, to, err := usageRange(c, time.Now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	a := accountusage.Read(ctx, client.(*resourceclient.Client).Conn(), from, to)
	if a.Err != nil {
		return a.Err
	}
	a.Connection = cmp.Or(inheritedFlag(c, "endpoint"), "local")
	return showUsage(c, []accountusage.Answer{a}, from, to)
}

func accountUsageAll(ctx context.Context, c *xli.Command) error {
	if inheritedFlag(c, "endpoint") != "" {
		return fmt.Errorf("--all-connections adds up every connection; leave out --endpoint (and CXZ_ENDPOINT)")
	}
	// One end for every connection, so that a day is the same day in each.
	from, to, err := usageRange(c, time.Now())
	if err != nil {
		return err
	}
	cfg, state, err := connectionSettings(c)
	if err != nil {
		return err
	}
	if cfg.Connections == nil {
		return fmt.Errorf("no connections are configured; name them under \"connections\" with cxz edit")
	}
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	names := cfg.Connections.Names()
	answers := make([]accountusage.Answer, len(names))
	hubs := &hubNodeLists{state: state}
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			entry := cfg.Connections.Entries[name]
			var hub string
			var kept []string
			var asking sync.WaitGroup
			asking.Go(func() { hub, kept = hubs.kept(ctx, entry.Resolve(state).Target) })
			a := connectionUsage(ctx, state, name, entry, from, to)
			asking.Wait()
			a.Connection, a.Hub, a.Kept = name, hub, kept
			answers[i] = a
		})
	}
	wg.Wait()
	return showUsage(c, answers, from, to)
}

func showUsage(c *xli.Command, answers []accountusage.Answer, from, to time.Time) error {
	report := accountusage.Merge(answers)
	for _, m := range report.Missing {
		fmt.Fprintf(c.ErrWriter, "%s was not counted: %s\n", m.Node, status.Convert(m.Err).Message())
	}
	if n := len(report.Missing); n > 0 && !slices.ContainsFunc(answers, func(a accountusage.Answer) bool { return a.Err == nil }) {
		return fmt.Errorf("no connection answered: %s", status.Convert(report.Missing[n-1].Err).Message())
	}
	for _, note := range usageNotes(answers, report) {
		fmt.Fprintln(c.ErrWriter, note)
	}
	return writeUsage(c, report, from, to)
}

func connectionUsage(ctx context.Context, state, name string, entry settings.Connection, from, to time.Time) accountusage.Answer {
	v, err := openConnection(ctx, state, name, entry, false, io.Discard)
	if err != nil {
		return accountusage.Answer{Err: err}
	}
	defer v.Conn.Close()
	return accountusage.Read(ctx, v.Conn, from, to)
}

// hubNodeLists asks each hub once for its nodes, whichever connections are some.
type hubNodeLists struct {
	state string
	mu    sync.Mutex
	asked map[string]func() []hubclient.Node
}

// kept is the hub that a target is a node of, and which accounts there it keeps,
// or nil when that is not to be known.
func (h *hubNodeLists) kept(ctx context.Context, target string) (hub string, keys []string) {
	e, err := transport.ParseEndpoint(target)
	if err != nil || e.Scheme != "hub" {
		return "", nil
	}
	login, err := hubclient.Find(h.state, e.Address)
	if err != nil {
		return "", nil
	}
	h.mu.Lock()
	if h.asked == nil {
		h.asked = map[string]func() []hubclient.Node{}
	}
	if h.asked[login.Origin] == nil {
		h.asked[login.Origin] = sync.OnceValue(func() []hubclient.Node {
			// Its nodes say themselves why they are not reached.
			nodes, _ := login.Nodes(ctx)
			return nodes
		})
	}
	ask := h.asked[login.Origin]
	h.mu.Unlock()
	want := strings.TrimPrefix(e.Node, "@")
	id, notID := uuid.Parse(e.Node)
	for _, n := range ask() {
		if notID == nil && n.ID == id.String() || notID != nil && n.Name == want {
			return login.Origin, n.KeptAccounts
		}
	}
	return login.Origin, nil
}

// usageNotes are what to know before comparing the numbers.
func usageNotes(answers []accountusage.Answer, report accountusage.Report) (notes []string) {
	for _, r := range report.Rows {
		i := slices.IndexFunc(report.Rows, func(v accountusage.Row) bool {
			return v.Account.GetAlias() == r.Account.GetAlias() && v.Account.GetAgent() == r.Account.GetAgent()
		})
		if r.Account.GetAlias() != "" && report.Rows[i].Account != r.Account && (!r.Kept || !report.Rows[i].Kept) {
			notes = append(notes, fmt.Sprintf("%s is listed more than once and not added up: an account that no hub keeps is its node's own, also under the same name", r.Account.GetAlias()))
		}
	}
	slices.Sort(notes)
	notes = slices.Compact(notes)
	var silent []string
	for _, a := range answers {
		if a.Omitted > 0 {
			notes = append(notes, fmt.Sprintf("%s has %d more accounts than it lists", a.Connection, a.Omitted))
		}
		if a.Hub != "" && a.Kept == nil && !slices.Contains(silent, a.Hub) {
			silent = append(silent, a.Hub)
			notes = append(notes, fmt.Sprintf("%s did not say which accounts it keeps; one that it took over from a node is listed for each node", a.Hub))
		}
	}
	if len(report.Ambiguous) > 0 {
		notes = append(notes, fmt.Sprintf("Without an installation ID: %s. If two connections lead to one of these, it is counted twice; a newer cxz reports the ID", strings.Join(report.Ambiguous, ", ")))
	}
	return notes
}

type missingJSON struct {
	Node   string `json:"node"`
	Reason string `json:"reason"`
}

type usageJSON struct {
	InputTokens        uint64  `json:"input_tokens"`
	OutputTokens       uint64  `json:"output_tokens"`
	CacheReadTokens    uint64  `json:"cache_read_tokens"`
	CacheWriteTokens   uint64  `json:"cache_write_tokens"`
	FinishedTurns      uint64  `json:"finished_turns"`
	TokenReportedTurns uint64  `json:"token_reported_turns"`
	ReportedCostUSD    float64 `json:"reported_cost_usd"`
	CostReportedTurns  uint64  `json:"cost_reported_turns"`
}

// dayJSON is a day by its UTC date.
type dayJSON struct {
	Date string `json:"date"`
	usageJSON
}

func usageOf(v *resource.ConversationStatsValues) usageJSON {
	return usageJSON{v.GetInputTokens(), v.GetOutputTokens(), v.GetCacheReadTokens(), v.GetCacheWriteTokens(), v.GetFinishedTurns(), v.GetTokenReportedTurns(), v.GetReportedCostUsd(), v.GetCostReportedTurns()}
}

func missingOf(all []accountusage.Missing) []missingJSON {
	out := []missingJSON{}
	for _, m := range all {
		out = append(out, missingJSON{m.Node, status.Convert(m.Err).Message()})
	}
	return out
}

func writeUsage(c *xli.Command, report accountusage.Report, from, to time.Time) error {
	switch outputFormat(c) {
	case "json":
		return writeUsageJSON(c.Writer, report, from, to)
	case "tsv":
		for _, r := range report.Rows {
			cells := []string{r.Account.GetAlias(), r.Account.GetName(), r.Account.GetAgent(), strings.Join(r.Nodes, ", "), strconv.Itoa(len(r.Nodes)), strconv.Itoa(r.Of())}
			cells = append(cells, usageNumbers(r.Total)...)
			kept := ""
			if r.Kept {
				kept = "yes"
			}
			cells = append(cells, kept, accountID(r.Account))
			for i, cell := range cells {
				cells[i] = tsvCell(cell)
			}
			if _, err := fmt.Fprintln(c.Writer, strings.Join(cells, "\t")); err != nil {
				return err
			}
		}
		return nil
	}
	if len(report.Rows) == 0 {
		_, err := fmt.Fprintln(c.Writer, "No results.")
		return err
	}
	var rows [][]string
	for _, r := range report.Rows {
		nodes, note := slices.Clone(r.Nodes), ""
		switch {
		case r.Total == nil && len(r.Missing) > 0:
			for _, m := range r.Missing {
				nodes = append(nodes, m.Node)
			}
			note = "unavailable: " + status.Convert(r.Missing[0].Err).Message()
		case len(r.Missing) > 0:
			note = fmt.Sprintf("incomplete: %d of %d nodes", len(r.Nodes), r.Of())
		}
		row := append([]string{cmp.Or(r.Account.GetAlias(), accountID(r.Account), "(no account)"), r.Account.GetAgent(), strings.Join(nodes, ", ")}, usageNumbers(r.Total)...)
		row = append(row, note)
		for i, cell := range row {
			row[i] = tableCell(cell)
		}
		rows = append(rows, row)
	}
	return writeTable(c.Writer, []string{"account", "agent", "nodes", "input", "output", "cache read", "cache write", "turns", "cost", "note"}, rows)
}

// usageNumbers are empty where nothing was reported, which is not zero.
func usageNumbers(v *resource.ConversationStatsValues) []string {
	if v == nil {
		return make([]string, 6)
	}
	out := []string{}
	for _, n := range []uint64{v.GetInputTokens(), v.GetOutputTokens(), v.GetCacheReadTokens(), v.GetCacheWriteTokens(), v.GetFinishedTurns()} {
		out = append(out, strconv.FormatUint(n, 10))
	}
	cost := ""
	if v.GetCostReportedTurns() > 0 {
		cost = strconv.FormatFloat(math.Round(v.GetReportedCostUsd()*1e4)/1e4, 'f', -1, 64)
	}
	return append(out, cost)
}

func accountID(a *resource.Account) string {
	if id, err := uuid.FromBytes(a.GetId()); err == nil {
		return id.String()
	}
	return hex.EncodeToString(a.GetId())
}

func writeUsageJSON(w io.Writer, report accountusage.Report, from, to time.Time) error {
	type row struct {
		ID          string        `json:"id,omitempty"`
		Alias       string        `json:"alias,omitempty"`
		Name        string        `json:"name,omitempty"`
		Agent       string        `json:"agent,omitempty"`
		AuthBackend string        `json:"auth_backend,omitempty"`
		KeptAtHub   bool          `json:"kept_at_hub"`
		Nodes       []string      `json:"nodes"`
		Of          int           `json:"of"`
		Incomplete  bool          `json:"incomplete"`
		Missing     []missingJSON `json:"missing"`
		Total       *usageJSON    `json:"total,omitempty"`
		Days        []dayJSON     `json:"days"`
	}
	out := struct {
		FromMS     int64         `json:"from_ms"`
		ToMS       int64         `json:"to_ms"`
		Accounts   []row         `json:"accounts"`
		NotCounted []missingJSON `json:"not_counted"`
		Ambiguous  []string      `json:"without_installation_id,omitempty"`
	}{from.UnixMilli(), to.UnixMilli(), []row{}, missingOf(report.Missing), report.Ambiguous}
	for _, r := range report.Rows {
		v := row{ID: accountID(r.Account), Alias: r.Account.GetAlias(), Name: r.Account.GetName(), Agent: r.Account.GetAgent(), AuthBackend: r.Account.GetAuthBackend(), KeptAtHub: r.Kept,
			Nodes: append([]string{}, r.Nodes...), Of: r.Of(), Incomplete: len(r.Missing) > 0, Missing: missingOf(r.Missing), Days: []dayJSON{}}
		if r.Total != nil {
			total := usageOf(r.Total)
			v.Total = &total
		}
		for _, day := range r.Days {
			v.Days = append(v.Days, dayJSON{day.GetDate(), usageOf(day.GetValues())})
		}
		out.Accounts = append(out.Accounts, v)
	}
	return writeJSON(w, out)
}
