// Package historywire is the history policy as the two APIs carry it, and what
// comes back from them. One conversion each way, so that a field one layer does
// not know of is not dropped by the layer between two that do.
package historywire

import (
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/proto"
)

// FromPolicy is a stored policy as it is answered. Zero in a budget still means
// "use the default", which is the policy's own rule rather than the wire's.
func FromPolicy(p historypolicy.Policy) *api.HistoryPolicy {
	v := &api.HistoryPolicy{
		Disabled: p.Disabled, MaxMib: int32(p.MaxMiB), RawMib: int32(p.RawMiB),
		WindowMib: int32(p.WindowMiB), WindowTurns: int32(p.WindowTurns),
		Records: &api.RecordCategories{},
	}
	for _, c := range historypolicy.Categories {
		if set, ok := p.Categories[c]; ok {
			v.Records.Items = append(v.Records.Items, category(c, set))
		}
	}
	for _, c := range p.Effective() {
		v.Effective = append(v.Effective, category(c.Category, c.CategoryPolicy))
	}
	return v
}

func category(c historypolicy.Category, p historypolicy.CategoryPolicy) *api.RecordCategory {
	return &api.RecordCategory{Category: string(c), Storage: string(p.Storage), Keep: string(p.Keep), Mib: number(p.MiB), Events: number(p.Events), Keys: number(p.Keys)}
}

func number(n *int) *int32 {
	if n == nil {
		return nil
	}
	return proto.Int32(int32(*n))
}

func limit(n *int32) *int {
	if n == nil {
		return nil
	}
	v := int(*n)
	return &v
}

// Save replaces the stored settings. A request changing only the general
// budgets preserves category overrides.
func Save(root string, v *api.HistoryPolicy) error {
	var current historypolicy.Policy
	if v.GetRecords() == nil {
		var err error
		current, err = historypolicy.Load(root)
		if err != nil {
			return err
		}
	}
	return historypolicy.Save(root, ToPolicy(v, current))
}

// ToPolicy applies the fields in v to a stored policy.
func ToPolicy(v *api.HistoryPolicy, stored historypolicy.Policy) historypolicy.Policy {
	p := historypolicy.Policy{
		Disabled: v.GetDisabled(), MaxMiB: int(v.GetMaxMib()), RawMiB: int(v.GetRawMib()),
		WindowMiB: int(v.GetWindowMib()), WindowTurns: int(v.GetWindowTurns()),
		Categories: stored.Categories,
	}
	if v.GetRecords() == nil {
		return p
	}
	p.Categories = map[historypolicy.Category]historypolicy.CategoryPolicy{}
	for _, c := range v.Records.Items {
		p.Categories[historypolicy.Category(c.Category)] = historypolicy.CategoryPolicy{
			Storage: historypolicy.Storage(c.Storage), Keep: historypolicy.Keep(c.Keep),
			MiB: limit(c.Mib), Events: limit(c.Events), Keys: limit(c.Keys),
		}
	}
	return p
}

// The two APIs define the same messages field by field.

func ToResource(v *api.HistoryPolicy) *resource.HistoryPolicy {
	out := &resource.HistoryPolicy{}
	convert(v, out)
	return out
}

func FromResource(v *resource.HistoryPolicy) *api.HistoryPolicy {
	out := &api.HistoryPolicy{}
	convert(v, out)
	return out
}

func convert(from, to proto.Message) {
	b, err := proto.Marshal(from)
	if err == nil {
		err = proto.Unmarshal(b, to)
	}
	if err != nil {
		// The definitions differ, which a test of this package finds.
		panic(err)
	}
}
