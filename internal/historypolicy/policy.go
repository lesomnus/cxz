// Package historypolicy configures cxz history only. Provider state is excluded.
package historypolicy

import (
	"encoding/json"
	"fmt"
	"github.com/lesomnus/cxz/internal/core"
	"os"
	"path/filepath"
)

const MiB = 1 << 20

type Policy struct {
	Disabled bool `json:"disabled,omitempty"`
	MaxMiB   int  `json:"max_mib,omitempty"`
	// RawMiB bounds the verbatim vendor stream on its own, because it is most
	// of a journal's bytes and none of its conversation. Without it the disk
	// budget is spent on telemetry, and the trim that follows takes the
	// conversation with it -- which is the one thing a journal is for.
	RawMiB      int                         `json:"raw_mib,omitempty"`
	WindowMiB   int                         `json:"window_mib,omitempty"`
	WindowTurns int                         `json:"window_turns,omitempty"`
	Categories  map[Category]CategoryPolicy `json:"categories,omitempty"`
}

// Records applies per-category overrides to the session's size budgets.
// max_mib scales the default history sizes, with a floor for conversation
// text. raw_mib sets the provider stream budget independently.
func (p Policy) Records() RecordPolicy {
	out := RecordPolicy{Disabled: p.Disabled, Categories: make(map[Category]CategoryPolicy)}
	// Keep the configured sizes even while removal is disabled.
	p.Disabled = false
	disk, _, _ := p.Limits()
	for _, c := range Categories {
		v, set := p.Categories[c]
		d := Default(c)
		if v.MiB == nil && d.Keep == KeepHistory && d.MiB != nil {
			switch c {
			case CategoryProviderStream:
				v.MiB = ptr(int(p.RawLimit() / MiB))
			case CategoryProviderReply:
				// Replies have a fixed default when recording is enabled.
			default:
				size := max(1, int(int64(*d.MiB)*disk/(100*MiB)))
				if c == CategoryConversation {
					size = max(*d.MiB, size)
				}
				v.MiB = ptr(size)
			}
		}
		if set || v.MiB != nil {
			out.Categories[c] = v
		}
	}
	return out
}

// Effective is every category with the limits in force, in their order.
func (p Policy) Effective() []CategoryValue {
	records := p.Records().InForce()
	out := make([]CategoryValue, 0, len(Categories))
	for _, c := range Categories {
		out = append(out, CategoryValue{c, records.Categories[c]})
	}
	return out
}

type CategoryValue struct {
	Category Category
	CategoryPolicy
}

// RawLimit is the telemetry budget in bytes, or zero for no bound. Disabling
// retention disables this with it: one switch turns off removal, not two.
func (p Policy) RawLimit() int64 {
	if p.Disabled {
		return 0
	}
	if p.RawMiB == 0 {
		return 20 * MiB
	}
	return int64(p.RawMiB) * MiB
}

func (p Policy) Limits() (disk int64, bytes, turns int) {
	disk = int64(p.MaxMiB) * MiB
	if disk == 0 {
		disk = 100 * MiB
	}
	if p.Disabled {
		disk = 0
	}
	bytes = p.WindowMiB * MiB
	if bytes == 0 {
		bytes = 10 * MiB
	}
	turns = p.WindowTurns
	if turns == 0 {
		turns = 200
	}
	return
}
func (p Policy) Validate() error {
	if p.MaxMiB < 0 || p.MaxMiB > 10240 || p.RawMiB < 0 || p.RawMiB > 10240 || p.WindowMiB < 0 || p.WindowMiB > 1024 || p.WindowTurns < 0 || p.WindowTurns > 10000 {
		return fmt.Errorf("invalid history limits (disk and vendor stream 1–10240 MiB, window 1–1024 MiB / 1–10000 turns; 0 uses default)")
	}
	return RecordPolicy{Categories: p.Categories}.Validate()
}
func Load(root string) (Policy, error) {
	var p Policy
	b, e := os.ReadFile(filepath.Join(root, "history-policy.json"))
	if os.IsNotExist(e) {
		return p, nil
	}
	if e != nil {
		return p, e
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, e
	}
	return p, p.Validate()
}
func Save(root string, p Policy) error {
	if e := p.Validate(); e != nil {
		return e
	}
	return core.WriteJSON(filepath.Join(root, "history-policy.json"), p)
}

// Window is a client-only preference, independent from the Manager disk policy.
type Window struct {
	MiB   int `json:"window_mib,omitempty"`
	Turns int `json:"window_turns,omitempty"`
}

func (w Window) Limits() (int, int) {
	_, b, t := (Policy{WindowMiB: w.MiB, WindowTurns: w.Turns}).Limits()
	return b, t
}
func (w Window) Validate() error { return (Policy{WindowMiB: w.MiB, WindowTurns: w.Turns}).Validate() }
