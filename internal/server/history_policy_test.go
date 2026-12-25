package server

import (
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

// A runtime keeps the budgets it was given. Zero still means "use the default",
// which is the policy's rule and not the wire's -- so a round trip through the
// API must not turn an unset budget into a configured zero.
func TestHistoryPolicyRoundTripKeepsUnsetBudgets(t *testing.T) {
	s := &Server{root: t.TempDir()}
	ctx := t.Context()
	out, err := s.GetHistoryPolicy(ctx, &api.Empty{})
	if err != nil || out.MaxMib != 0 || out.RawMib != 0 {
		t.Fatal("a fresh runtime reported configured budgets", out, err)
	}
	if out, err = s.SetHistoryPolicy(ctx, &api.HistoryPolicy{MaxMib: 25, RawMib: 5}); err != nil {
		t.Fatal(err)
	}
	if out.MaxMib != 25 || out.RawMib != 5 || out.Disabled {
		t.Fatal("not what was set", out)
	}
	// And it is on disk as the policy, with the defaults the policy applies.
	p, err := historypolicy.Load(s.root)
	if err != nil || p.MaxMiB != 25 || p.RawMiB != 5 {
		t.Fatal(p, err)
	}
	if disk, _, _ := p.Limits(); disk != 25*historypolicy.MiB || p.RawLimit() != 5*historypolicy.MiB {
		t.Fatal("limits", disk, p.RawLimit())
	}
	// Turning retention off survives the round trip, because it is the one
	// setting that means "remove nothing" rather than "use the default".
	if out, err = s.SetHistoryPolicy(ctx, &api.HistoryPolicy{Disabled: true}); err != nil || !out.Disabled {
		t.Fatal(out, err)
	}
	if p, err = historypolicy.Load(s.root); err != nil || !p.Disabled {
		t.Fatal(p, err)
	}
	if disk, _, _ := p.Limits(); disk != 0 || p.RawLimit() != 0 {
		t.Fatal("a disabled policy kept a budget", disk, p.RawLimit())
	}
}

// Categories are kept through a save by a client that has not heard of them, are
// answered with every limit in force, and are refused when they cannot be done.
func TestHistoryPolicyCategories(t *testing.T) {
	s := &Server{root: t.TempDir()}
	ctx := t.Context()
	eight := int32(8)
	set := &api.HistoryPolicy{Records: &api.RecordCategories{Items: []*api.RecordCategory{{Category: "work_detail", Mib: &eight}}}}
	if _, err := s.SetHistoryPolicy(ctx, set); err != nil {
		t.Fatal(err)
	}
	out, err := s.SetHistoryPolicy(ctx, &api.HistoryPolicy{RawMib: 5})
	if err != nil || len(out.Records.GetItems()) != 1 {
		t.Fatal(out, err)
	}
	in := map[string]int32{}
	for _, c := range out.Effective {
		in[c.Category] = c.GetMib()
	}
	if in["work_detail"] != 8 || in["provider_stream"] != 5 || in["conversation"] != 64 {
		t.Fatal(in)
	}
	for _, bad := range []*api.RecordCategory{{Category: "conversation", Storage: "off"}, {Category: "work_detail", Storage: "memory"}, {Category: "nothing"}} {
		if _, err := s.SetHistoryPolicy(ctx, &api.HistoryPolicy{Records: &api.RecordCategories{Items: []*api.RecordCategory{bad}}}); err == nil {
			t.Error("accepted", bad)
		}
	}
	if again, err := s.GetHistoryPolicy(ctx, &api.Empty{}); err != nil || len(again.Records.Items) != 1 {
		t.Fatal("a refused save changed the policy", again, err)
	}
}
