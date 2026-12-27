package historywire

import (
	"reflect"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"google.golang.org/protobuf/proto"
)

func ptr(n int) *int { return &n }

// A policy that has been through both APIs says what it said: a limit of zero is
// not a limit nobody set.
func TestAPolicySurvivesBothAPIs(t *testing.T) {
	p := historypolicy.Policy{Disabled: true, MaxMiB: 50, RawMiB: 5, WindowMiB: 3, WindowTurns: 7, Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{
		historypolicy.CategoryWorkDetail:    {MiB: ptr(0), Events: ptr(9)},
		historypolicy.CategoryProviderReply: {Storage: historypolicy.StorageDisk},
		historypolicy.CategoryModelCatalog:  {Keys: ptr(3)},
		historypolicy.CategoryAvailability:  {Keep: historypolicy.KeepHistory},
	}}
	v := FromPolicy(p)
	v.Targets = []*api.RetentionTarget{{Project: "p", State: "failed", Message: "m"}}
	back := FromResource(ToResource(v))
	if !proto.Equal(back, v) {
		t.Fatalf("%v\n%v", v, back)
	}
	if got := ToPolicy(back, historypolicy.Policy{}); !reflect.DeepEqual(got, p) {
		t.Fatalf("%+v", got)
	}
	if len(back.Effective) != len(historypolicy.Categories) || back.Effective[0].GetMib() != 64 {
		t.Fatal(back.Effective)
	}
}

// A budget-only change preserves the categories. An explicit empty list clears them.
func TestASaveThatDoesNotMentionCategoriesKeepsThem(t *testing.T) {
	stored := historypolicy.Policy{Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryWorkDetail: {MiB: ptr(1)}}}
	if got := ToPolicy(&api.HistoryPolicy{MaxMib: 25}, stored); got.MaxMiB != 25 || !reflect.DeepEqual(got.Categories, stored.Categories) {
		t.Fatal(got)
	}
	if got := ToPolicy(&api.HistoryPolicy{Records: &api.RecordCategories{}}, stored); len(got.Categories) != 0 {
		t.Fatal("could not be cleared", got)
	}
}
