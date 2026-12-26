//go:build !windows

package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/tab"
)

const recordsSynop = "The limits are the installation's and hold for each session. Going over one removes the oldest records of that kind for good.\n\n" +
	"  CATEGORY=MIB        a size limit, 1 to 10240, unlimited or default\n" +
	"  provider_reply=on   record the provider's replies verbatim, or off; provider_stream too\n" +
	"  max-mib=MIB         the overall budget the other limits scale with, or default\n" +
	"  raw-mib=MIB         the older name of provider_stream's limit, or default\n" +
	"  removal=off         remove nothing, or on\n\n" +
	"  cxz manager records set --yes work_detail=64 provider_reply=on"

// recordsCommand is Settings → What a session records, for a script.
func recordsCommand() *xli.Command {
	g := commandGroup("records", "Show and set how much each session records")
	ls := &xli.Command{Name: "ls", Brief: "Show the limits in force", Flags: flg.Flags{formatFlag()}, Handler: withConnection(recordsList)}
	values := &arg.RestStrings{Name: "KEY=VALUE", Brief: "What to change; the rest stays"}
	values.Handler = arg.OnTab[[]string](func(_ context.Context, t tab.Tab) error {
		for _, c := range sizedRecords() {
			t.Value(string(c) + "=")
		}
		for _, v := range []string{"max-mib=", "raw-mib=", "removal=on", "removal=off"} {
			t.Value(v)
		}
		return nil
	})
	set := &xli.Command{Name: "set", Brief: "Change limits; what is over a lower one is removed for good", Synop: recordsSynop,
		Flags: flg.Flags{
			switchFlag("yes", "Confirm the change; without it only what would change is shown"),
			switchFlag("apply-to-existing", "Also hold sessions from before there were limits per kind to them; this cannot be taken back"),
			formatFlag(),
		},
		Args: arg.Args{values}, Handler: withConnection(recordsSet)}
	g.Commands = xli.Commands{ls, set}
	return g
}

// sizedRecords are the kinds with a size, which are the ones the settings show.
func sizedRecords() []historypolicy.Category {
	var out []historypolicy.Category
	for _, c := range historypolicy.Categories {
		if historypolicy.Default(c).MiB != nil {
			out = append(out, c)
		}
	}
	return out
}

func recordsList(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	v, err := client.GetHistoryPolicy(ctx, &api.Empty{})
	if err != nil {
		return err
	}
	return writeRecords(c, v)
}

func writeRecords(c *xli.Command, v *api.HistoryPolicy) error {
	if outputFormat(c) == "json" {
		return writeJSON(c.Writer, v)
	}
	p := historywire.ToPolicy(v, historypolicy.Policy{})
	from := func(set bool) string {
		if set {
			return "set"
		}
		return "default"
	}
	rows := [][]string{
		{"max-mib", budget("max-mib", p.MaxMiB), from(p.MaxMiB > 0)},
		{"raw-mib", budget("raw-mib", p.RawMiB), from(p.RawMiB > 0)},
		{"removal", onOff(!p.Disabled), from(p.Disabled)},
	}
	if len(v.Effective) > 0 {
		for _, category := range sizedRecords() {
			_, set := p.Categories[category]
			rows = append(rows, []string{string(category), recordLimitOf(p, category), from(set)})
		}
	}
	if err := writeTable(c.Writer, []string{"record", "limit", "from"}, rows); err != nil {
		return err
	}
	switch {
	case len(v.Effective) == 0:
		fmt.Fprintln(c.ErrWriter, "This server has no limits per kind of record; update it to have them.")
	case !p.ApplyToExisting:
		fmt.Fprintln(c.ErrWriter, "Sessions from before there were limits per kind are kept by max-mib and raw-mib alone; cxz manager records set --apply-to-existing includes them.")
	}
	return nil
}

// budget is one of the two older limits, whose zero is the default.
func budget(key string, mib int) string {
	p := historypolicy.Policy{MaxMiB: mib, RawMiB: mib}
	bytes := p.RawLimit()
	if key == "max-mib" {
		bytes, _, _ = p.Limits()
	}
	return fmt.Sprintf("%d MiB", bytes/historypolicy.MiB)
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func recordLimitOf(p historypolicy.Policy, c historypolicy.Category) string {
	records := p.Records()
	if records.Storage(c) == historypolicy.StorageOff {
		return "not recorded"
	}
	if v := records.For(c).MiB; v != nil && *v > 0 {
		return fmt.Sprintf("%d MiB", *v)
	}
	return "unlimited"
}

// changeRecords applies KEY=VALUE to a policy and says what each one changed.
func changeRecords(p historypolicy.Policy, values []string, categories bool) (historypolicy.Policy, []string, error) {
	next := p
	next.Categories = maps.Clone(p.Categories)
	if next.Categories == nil {
		next.Categories = map[historypolicy.Category]historypolicy.CategoryPolicy{}
	}
	var changes []string
	change := func(key, from, to string) {
		if from != to {
			changes = append(changes, fmt.Sprintf("%s: %s → %s", key, from, to))
		}
	}
	for _, item := range values {
		key, value, ok := strings.Cut(item, "=")
		if !ok || value == "" {
			return p, nil, fmt.Errorf("%q is not KEY=VALUE; see cxz manager records set --help", item)
		}
		switch key {
		case "removal":
			if value != "on" && value != "off" {
				return p, nil, fmt.Errorf("removal must be on or off")
			}
			before := next.Disabled
			next.Disabled = value == "off"
			change(key, onOff(!before), value)
			continue
		case "max-mib", "raw-mib":
			target := &next.MaxMiB
			if key == "raw-mib" {
				target = &next.RawMiB
			}
			n := 0
			if value != "default" {
				var err error
				if n, err = recordSize(key, value); err != nil {
					return p, nil, err
				}
			}
			change(key, budget(key, *target), budget(key, n))
			*target = n
			continue
		}
		category := historypolicy.Category(key)
		if !slices.Contains(sizedRecords(), category) {
			var names []string
			for _, c := range sizedRecords() {
				names = append(names, string(c))
			}
			return p, nil, fmt.Errorf("unknown record %q; use max-mib, raw-mib, removal, %s", key, strings.Join(names, ", "))
		}
		if !categories {
			return p, nil, fmt.Errorf("this server has no limits per kind of record; update it, or use max-mib and raw-mib")
		}
		before := recordLimitOf(next, category)
		was := next.Categories[category]
		set := was
		switch value {
		case "default":
			set.MiB, set.Storage = nil, ""
		case "on", "off":
			if !historypolicy.CanTurnOff(category) {
				return p, nil, fmt.Errorf("%s is always recorded; give it a size", key)
			}
			set.Storage = historypolicy.StorageDisk
			if value == "off" {
				set.Storage = historypolicy.StorageOff
			}
		case "unlimited":
			set.MiB = ptr(0)
		default:
			n, err := recordSize(key, value)
			if err != nil {
				return p, nil, err
			}
			set.MiB = &n
		}
		if set == (historypolicy.CategoryPolicy{}) {
			delete(next.Categories, category)
		} else {
			next.Categories[category] = set
		}
		after := recordLimitOf(next, category)
		if before == after && !reflect.DeepEqual(next.Categories[category], was) {
			changes = append(changes, fmt.Sprintf("%s: stays %s, whatever max-mib becomes", key, after))
		}
		change(key, before, after)
	}
	return next, changes, next.Validate()
}

func recordSize(key, value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 10240 {
		return 0, fmt.Errorf("%s=%s: a size is 1 to 10240 (MiB)", key, value)
	}
	return n, nil
}

func recordsSet(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	values, _ := arg.Get[[]string](c, "KEY=VALUE")
	existing := flg.MustGet[bool](c, "apply-to-existing")
	if len(values) == 0 && !existing {
		return fmt.Errorf("name what to change as KEY=VALUE; see cxz manager records set --help")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	v, err := client.GetHistoryPolicy(ctx, &api.Empty{})
	if err != nil {
		return err
	}
	stored := historywire.ToPolicy(v, historypolicy.Policy{})
	next, changes, err := changeRecords(stored, values, len(v.Effective) > 0)
	if err != nil {
		return err
	}
	if existing && !stored.ApplyToExisting {
		if len(v.Effective) == 0 {
			return fmt.Errorf("this server has no limits per kind of record; update it")
		}
		next.ApplyToExisting = true
		changes = append(changes, "sessions from before there were limits per kind: held to every one of them, permanently")
	}
	for _, line := range changes {
		fmt.Fprintln(c.ErrWriter, line)
	}
	if len(changes) == 0 {
		fmt.Fprintln(c.ErrWriter, "Nothing changes.")
		return writeRecords(c, v)
	}
	if !flg.MustGet[bool](c, "yes") {
		return fmt.Errorf("what a session holds over a limit is permanently removed, the oldest first; the provider's own files are not touched; pass --yes to confirm")
	}
	out, err := client.SetHistoryPolicy(ctx, historywire.FromPolicy(next))
	if err != nil {
		return err
	}
	writeRecordTargets(c.ErrWriter, out)
	return writeRecords(c, out)
}

// writeRecordTargets says which projects a save did not reach.
func writeRecordTargets(w io.Writer, v *api.HistoryPolicy) {
	fmt.Fprintln(w, "Saved; running sessions apply it at their next check.")
	waiting := 0
	for _, t := range v.GetTargets() {
		switch t.State {
		case "pending":
			waiting++
		case "outdated":
			fmt.Fprintf(w, "%s: its runtime is older than these limits and keeps to the ones it knows.\n", plainText(t.Project))
		case "failed":
			fmt.Fprintf(w, "%s: not applied. %s\n", plainText(t.Project), plainText(t.Message))
		}
	}
	if waiting > 0 {
		fmt.Fprintf(w, "%d stopped project(s) take it when they start.\n", waiting)
	}
}
