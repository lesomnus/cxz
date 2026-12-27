package accountusage

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/resourceid"
	"github.com/lesomnus/cxz/resource"
)

const made = "hub-0123456789abcdef0123456789abcdef"

var errAway = errors.New("away")

// used is an account by its profile key, which its id is made of, with input
// tokens by day.
func used(key, alias string, days map[string]uint64, change ...func(*resource.Account)) Usage {
	a := resource.Account_builder{Id: resourceid.Bytes(9, key), ProfileKey: key, Alias: alias, Agent: "claude", AuthBackend: "project-local-oauth"}.Build()
	for _, f := range change {
		f(a)
	}
	total := &resource.ConversationStatsValues{}
	out := Usage{Account: a, Total: total}
	for date, tokens := range days {
		v := resource.ConversationStatsValues_builder{InputTokens: &tokens}.Build()
		add(total, v)
		out.Days = append(out.Days, resource.ConversationStatsDay_builder{Date: &date, Values: v}.Build())
	}
	return out
}

func day(tokens uint64) map[string]uint64 { return map[string]uint64{"2026-10-01": tokens} }

func pinned(to string) func(*resource.Account) {
	return func(a *resource.Account) { a.SetLoginIdentity(to) }
}

// told is a row in one line: what it is called, over which nodes, how much, and
// who is missing.
func told(rows []Row) string {
	var out []string
	for _, r := range rows {
		line := fmt.Sprintf("%s@%s=", r.Account.GetAlias(), strings.Join(r.Nodes, "+"))
		if r.Total == nil {
			line += "?"
		} else {
			line += fmt.Sprint(r.Total.GetInputTokens())
		}
		for _, m := range r.Missing {
			line += " -" + m.Node
		}
		if len(r.Missing) > 0 {
			line += fmt.Sprintf(" %d/%d", len(r.Nodes), r.Of())
		}
		if !r.Kept {
			line += " own"
		}
		out = append(out, line)
	}
	return strings.Join(out, "; ")
}

func TestMerge(t *testing.T) {
	const hub, other = "https://a.example", "https://b.example"
	for _, tc := range []struct {
		name    string
		answers []Answer
		want    string
	}{
		{"how a Claude account logs in on a node makes it no other account", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{made}, Accounts: []Usage{used(made, "work", day(3))}},
			{Connection: "lap", Installation: "2", Hub: hub, Kept: []string{made}, Accounts: []Usage{used(made, "work", day(4), func(a *resource.Account) { a.SetAuthBackend("brokered-access-token") })}},
		}, "work@box+lap=7"},
		{"an account made at the hub is one, whatever it is called", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{made}, Accounts: []Usage{used(made, "work", day(3))}},
			{Connection: "lap", Installation: "2", Hub: hub, Kept: []string{made}, Accounts: []Usage{used(made, "office", day(4))}},
		}, "work@box+lap=7"},
		{"one name on two nodes is two accounts", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{}, Accounts: []Usage{used("work", "work", day(3))}},
			{Connection: "lap", Installation: "2", Accounts: []Usage{used("work", "work", day(4))}},
		}, "work@box=3 own; work@lap=4 own"},
		{"one the hub took over from a node is one where it keeps it", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(3))}},
			{Connection: "lap", Installation: "2", Hub: hub, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(4))}},
			{Connection: "old", Installation: "3", Hub: hub, Kept: []string{}, Accounts: []Usage{used("work", "work", day(5))}},
			{Connection: "far", Installation: "4", Hub: other, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(6))}},
		}, "work@box+lap=7; work@far=6; work@old=5 own"},
		{"one installation is counted once, by the connection that answered", []Answer{
			{Connection: "direct", Installation: "1", Err: errAway},
			{Connection: "node", Installation: "1", Hub: hub, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(3))}},
			{Connection: "again", Installation: "1", Accounts: []Usage{used("work", "work", day(3))}},
			{Connection: "lap", Installation: "2", Hub: hub, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(4))}},
		}, "work@direct, node, again+lap=7"},
		{"a node that does not answer makes it incomplete, but nobody's own", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{made}, Accounts: []Usage{used(made, "work", day(3)), used("mine", "mine", day(1))}},
			{Connection: "off", Hub: hub, Kept: []string{made}, Err: errAway},
			{Connection: "without", Hub: hub, Kept: []string{}, Err: errAway},
			{Connection: "unknown", Err: errAway},
		}, "mine@box=1 own; work@box=3 -off -unknown 1/3"},
		{"so does one account that failed, or that was not listed", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{made}, Accounts: []Usage{used(made, "work", day(3))}, Omitted: 2},
			{Connection: "lap", Installation: "2", Hub: hub, Kept: []string{made}, Accounts: []Usage{{Account: used(made, "work", nil).Account, Err: errAway}}},
			{Connection: "big", Installation: "3", Hub: hub, Kept: []string{made}, Omitted: 1},
		}, "work@box=3 -lap -big 1/3"},
		{"nothing answered is not zero", []Answer{
			{Connection: "box", Installation: "1", Accounts: []Usage{{Account: used(made, "work", nil).Account, Err: errAway}}},
		}, "work@=? -box 0/1"},
		{"another agent is another account", []Answer{
			{Connection: "box", Installation: "1", Hub: hub, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(3))}},
			{Connection: "lap", Installation: "2", Hub: hub, Kept: []string{"work"}, Accounts: []Usage{used("work", "work", day(4), func(a *resource.Account) { a.SetAgent("codex") })}},
		}, "work@box=3; work@lap=4"},
		{"logins of two provider accounts are two", []Answer{
			{Connection: "a", Installation: "1", Accounts: []Usage{used(made, "work", day(1), pinned("alice"))}},
			{Connection: "b", Installation: "2", Accounts: []Usage{used(made, "work", day(2), pinned("bob"))}},
			{Connection: "c", Installation: "3", Accounts: []Usage{used(made, "work", day(4), pinned("alice"))}},
			{Connection: "d", Installation: "4", Accounts: []Usage{used(made, "work", day(8))}},
			{Connection: "e", Installation: "5", Accounts: []Usage{used(made, "work", day(16))}},
		}, "work@a+c=5; work@b=2; work@d=8; work@e=16"},
		{"a login that is not pinned disputes nothing", []Answer{
			{Connection: "a", Installation: "1", Accounts: []Usage{used(made, "work", day(1), pinned("alice"))}},
			{Connection: "b", Installation: "2", Accounts: []Usage{used(made, "work", day(2))}},
		}, "work@a+b=3"},
	} {
		if got := told(Merge(tc.answers).Rows); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

func TestMergeAddsDaysByTheDateReported(t *testing.T) {
	first := used(made, "work", nil)
	first.Total = &resource.ConversationStatsValues{}
	for _, v := range []struct {
		date string
		n    uint64
	}{{"2026-10-02", 5}, {"2026-10-04", 1}} {
		first.Days = append(first.Days, resource.ConversationStatsDay_builder{Date: &v.date, Values: resource.ConversationStatsValues_builder{InputTokens: &v.n}.Build()}.Build())
	}
	first.Total.SetReportedCostUsd(0.1)
	second := used(made, "work", map[string]uint64{"2026-10-01": 7})
	second.Days = append(second.Days, resource.ConversationStatsDay_builder{Date: new("2026-10-02"), Values: resource.ConversationStatsValues_builder{InputTokens: new(uint64(3))}.Build()}.Build())
	second.Total.SetReportedCostUsd(0.2)
	row := Merge([]Answer{{Connection: "a", Installation: "1", Accounts: []Usage{first}}, {Connection: "b", Installation: "2", Accounts: []Usage{second}}}).Rows[0]
	var got []string
	for _, d := range row.Days {
		got = append(got, fmt.Sprint(d.GetDate(), "=", d.GetValues().GetInputTokens()))
	}
	if s := strings.Join(got, " "); s != "2026-10-01=7 2026-10-02=8 2026-10-04=1" || row.Total.GetReportedCostUsd() != 0.3 {
		t.Fatal(s, row.Total)
	}
	if first.Days[0].GetValues().GetInputTokens() != 5 {
		t.Fatal("adding up changed an answer")
	}
}

func TestMergeSaysWhatCouldBeCountedTwice(t *testing.T) {
	for _, tc := range []struct {
		answers []Answer
		want    int
	}{
		{[]Answer{{Installation: "x"}, {Installation: "y"}}, 0},
		{[]Answer{{Installation: "x"}, {}}, 0},
		{[]Answer{{Installation: "x"}, {}, {}}, 2},
		{[]Answer{{Installation: "x"}, {Unidentified: true}}, 1},
		{[]Answer{{Unidentified: true}, {Err: errAway}}, 0},
	} {
		if got := Merge(tc.answers).Ambiguous; len(got) != tc.want {
			t.Errorf("%+v: %v", tc.answers, got)
		}
	}
}
