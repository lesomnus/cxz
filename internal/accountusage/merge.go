package accountusage

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/resource"
)

// Missing is a node that is not in a number, and why.
type Missing struct {
	Node string
	Err  error
}

// Row is one account, over the nodes that have it.
type Row struct {
	Account *resource.Account
	// Kept is an account that a hub keeps, and so the same one on several nodes.
	// Any other is one node's own, whatever it is called.
	Kept bool
	// Nodes are the ones whose usage is in the total.
	Nodes []string
	// Missing have the account, or may have it, and are not in the total.
	Missing []Missing
	// Total is nil when no node answered for it.
	Total *resource.ConversationStatsValues
	// Days are by the UTC date that the nodes report.
	Days []*resource.ConversationStatsDay

	hub string
}

// Of is how many nodes the total should have been over.
func (r Row) Of() int { return len(r.Nodes) + len(r.Missing) }

// Report is all accounts over all connections.
type Report struct {
	Rows []Row
	// Missing are the connections nothing is known of.
	Missing []Missing
	// Ambiguous are connections that could be one installation and did not say
	// so. If they are, what is there is counted twice.
	Ambiguous []string
}

// hubMade is a key that a hub made for an account. It is random, so two nodes
// have it only from there. An account that was a node's first keeps that node's
// key, which is its alias, and only the hub can say of it that it is the hub's.
var hubMade = regexp.MustCompile(`^hub-[0-9a-f]{32}$`)

// Merge makes one row of each account.
func Merge(answers []Answer) Report {
	var report Report
	nodes := installations(answers)
	var unnamed []string
	counted, unidentified := 0, false
	for _, n := range nodes {
		if n.Err != nil {
			report.Missing = append(report.Missing, Missing{n.Connection, n.Err})
			continue
		}
		counted++
		if n.Installation == "" {
			unnamed = append(unnamed, n.Connection)
			unidentified = unidentified || n.Unidentified
		}
	}
	// One that has no id can only be another such. One that did not say may be any.
	if len(unnamed) > 1 || unidentified && counted > 1 {
		report.Ambiguous = unnamed
	}

	type identity struct{ hub, id, agent, backend, pin string }
	type entry struct {
		node int
		of   identity // The zero value is an account of the node's own.
		Usage
	}
	var entries []entry
	pins := map[identity]map[string]bool{}
	for i, n := range nodes {
		for _, v := range n.Accounts {
			e := entry{node: i, Usage: v}
			key := v.Account.GetProfileKey()
			if hub, ok := n.keeps(key); ok {
				e.of = identity{hub: hub, id: cmp.Or(string(v.Account.GetId()), key), agent: v.Account.GetAgent(), backend: v.Account.GetAuthBackend()}
				if accounts.ChoosesLogin(e.of.agent) {
					e.of.backend = "" // Each node chooses how such an account logs in.
				}
				if pin := v.Account.GetLoginIdentity(); pin != "" {
					if pins[e.of] == nil {
						pins[e.of] = map[string]bool{}
					}
					pins[e.of][pin] = true
				}
			}
			entries = append(entries, e)
		}
	}
	rows := map[identity]int{}
	for _, e := range entries {
		// Logins of two provider accounts are not one account, though the hub has
		// them as one. A login that is not pinned could then be of either.
		pin := e.Account.GetLoginIdentity()
		disputed := len(pins[e.of]) > 1
		kept := e.of != (identity{})
		if disputed {
			e.of.pin = pin
		}
		at, ok := rows[e.of]
		if !ok || !kept || disputed && pin == "" {
			at = len(report.Rows)
			report.Rows = append(report.Rows, Row{Account: e.Account, Kept: kept, hub: e.of.hub})
			if kept && (!disputed || pin != "") {
				rows[e.of] = at
			}
		}
		report.Rows[at].take(nodes[e.node].Connection, e.Usage)
	}
	for i := range report.Rows {
		r := &report.Rows[i]
		if !r.Kept {
			continue
		}
		for _, n := range nodes {
			why := n.Err
			if why == nil && n.Omitted > 0 && !r.on(n.Connection) {
				why = omitted(n.Omitted)
			}
			if why != nil && n.mayHave(r.hub, r.Account.GetProfileKey()) {
				r.Missing = append(r.Missing, Missing{n.Connection, why})
			}
		}
	}
	slices.SortStableFunc(report.Rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Account.GetAlias(), b.Account.GetAlias()), cmp.Compare(a.first(), b.first()))
	})
	return report
}

// installations are the answers, with those of one installation taken for one,
// under all its names and by the one that answered.
func installations(answers []Answer) []Answer {
	var out []Answer
	at := map[string]int{}
	for _, a := range answers {
		i, ok := at[a.Installation]
		if a.Installation == "" || !ok {
			at[a.Installation] = len(out)
			out = append(out, a)
			continue
		}
		had := out[i]
		if had.Err != nil && a.Err == nil {
			had, a = a, had
			had.Connection, a.Connection = a.Connection, had.Connection
		}
		had.Connection += ", " + a.Connection
		if had.Hub == "" || had.Kept == nil && a.Kept != nil {
			had.Hub, had.Kept = a.Hub, a.Kept
		}
		out[i] = had
	}
	return out
}

// keeps reports whether the account of a key there is a hub's. Which hub it is
// matters to a key that the hub took over from a node: another may have as well.
func (a Answer) keeps(key string) (hub string, ok bool) {
	if hubMade.MatchString(key) {
		return "", true
	}
	return a.Hub, key != "" && slices.Contains(a.Kept, key)
}

// mayHave reports whether an account kept at a hub could be there for all that is
// known.
func (a Answer) mayHave(hub, key string) bool {
	return a.Kept == nil || slices.Contains(a.Kept, key) && (hub == "" || hub == a.Hub)
}

func (r *Row) take(node string, v Usage) {
	if v.Err != nil {
		r.Missing = append(r.Missing, Missing{node, v.Err})
		return
	}
	r.Nodes = append(r.Nodes, node)
	if r.Total == nil {
		r.Total = &resource.ConversationStatsValues{}
	}
	add(r.Total, v.Total)
	for _, day := range v.Days {
		i, ok := slices.BinarySearchFunc(r.Days, day.GetDate(), func(d *resource.ConversationStatsDay, date string) int { return strings.Compare(d.GetDate(), date) })
		if !ok {
			date := day.GetDate()
			r.Days = slices.Insert(r.Days, i, resource.ConversationStatsDay_builder{Date: &date, Values: &resource.ConversationStatsValues{}}.Build())
		}
		add(r.Days[i].GetValues(), day.GetValues())
	}
}

func (r Row) on(node string) bool {
	return slices.Contains(r.Nodes, node) || slices.ContainsFunc(r.Missing, func(m Missing) bool { return m.Node == node })
}

func (r Row) first() string {
	if len(r.Nodes) > 0 {
		return r.Nodes[0]
	}
	if len(r.Missing) > 0 {
		return r.Missing[0].Node
	}
	return ""
}

func add(to, v *resource.ConversationStatsValues) {
	to.SetEvents(to.GetEvents() + v.GetEvents())
	to.SetInputMessages(to.GetInputMessages() + v.GetInputMessages())
	to.SetAssistantEvents(to.GetAssistantEvents() + v.GetAssistantEvents())
	to.SetConversationBytes(to.GetConversationBytes() + v.GetConversationBytes())
	to.SetEventContentBytes(to.GetEventContentBytes() + v.GetEventContentBytes())
	to.SetFinishedTurns(to.GetFinishedTurns() + v.GetFinishedTurns())
	to.SetInputTokens(to.GetInputTokens() + v.GetInputTokens())
	to.SetOutputTokens(to.GetOutputTokens() + v.GetOutputTokens())
	to.SetCacheReadTokens(to.GetCacheReadTokens() + v.GetCacheReadTokens())
	to.SetCacheWriteTokens(to.GetCacheWriteTokens() + v.GetCacheWriteTokens())
	to.SetTokenReportedTurns(to.GetTokenReportedTurns() + v.GetTokenReportedTurns())
	to.SetCostReportedTurns(to.GetCostReportedTurns() + v.GetCostReportedTurns())
	// Adding dollars in binary leaves digits nobody reported.
	to.SetReportedCostUsd(math.Round((to.GetReportedCostUsd()+v.GetReportedCostUsd())*1e9) / 1e9)
}
