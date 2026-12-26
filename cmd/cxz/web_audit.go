//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

// auditDocument is the audit as a browser reads it, and `--format json`.
type auditDocument struct {
	// Entries are the last ones, the oldest first.
	Entries []hostaudit.Entry `json:"entries"`
}

func readAudit(root string, n int) (auditDocument, error) {
	entries, err := hostaudit.Read(root, n)
	return auditDocument{entries}, err
}

// hostAudit is where a gateway records the changes of its host. The container of
// one has it mounted; elsewhere, as on Kubernetes, it only has its log.
func hostAudit(root string, published bool) (*hostaudit.Log, error) {
	if published {
		return hostaudit.Open(os.Getenv(hostaudit.Env)), nil
	}
	dir, err := hostaudit.Prepare(root)
	return hostaudit.Open(dir), err
}

func webAuditCommand() *xli.Command {
	return &xli.Command{Name: "audit", Brief: "Show who changed this host's settings from a browser", Flags: flg.Flags{
		&flg.Int{Name: "tail", Alias: 'n', Brief: "How many of the last ones to show", Default: ptr(50)},
		&flg.String{Name: "format", Brief: "Output format: table or json", Default: remoteDefault("table")},
	}, Handler: onRun(webAudit)}
}

func webAudit(ctx context.Context, c *xli.Command) error {
	n, format := flg.MustGet[int](c, "tail"), flg.MustGet[string](c, "format")
	if n < 1 {
		return fmt.Errorf("tail must be at least 1")
	}
	if format != "table" && format != "json" {
		return fmt.Errorf("format must be table or json")
	}
	v, err := readAudit(stateFrom(ctx), n)
	if err != nil {
		return err
	}
	if format == "json" {
		return json.NewEncoder(c.Writer).Encode(v)
	}
	if len(v.Entries) == 0 {
		if _, err = os.Stat(hostaudit.Dir(stateFrom(ctx))); os.IsNotExist(err) {
			fmt.Fprintln(c.ErrWriter, "No gateway has kept a record here yet. One from before there was a record has it in its log only; see cxz web status.")
			return nil
		}
		fmt.Fprintln(c.ErrWriter, "No change to this host was asked for from a browser.")
		return nil
	}
	w := tabwriter.NewWriter(c.Writer, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TIME\tWHO\tFROM\tAT\tANSWER\tCHANGE")
	for _, e := range v.Entries {
		what := e.What
		if what == "" {
			what = e.Method + " " + e.Path
		}
		// Part of it is what somebody typed in a browser.
		row := []string{e.Who, e.From, e.At, fmt.Sprint(e.Status), what}
		fmt.Fprint(w, e.Time.Local().Format(time.DateTime))
		for _, cell := range row {
			fmt.Fprint(w, "\t"+tsvCell(cell))
		}
		fmt.Fprintln(w)
	}
	return w.Flush()
}
