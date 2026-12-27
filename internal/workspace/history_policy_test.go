package workspace

import (
	"errors"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
)

// A project that did not take the policy is not reported as one that did.
func TestWhatBecameOfASaveIsSaidPerProject(t *testing.T) {
	now := historywire.FromPolicy(historypolicy.Policy{})
	for _, tc := range []struct {
		reply   *api.HistoryPolicy
		running bool
		err     error
		want    string
	}{
		{now, true, nil, "applied"},
		{&api.HistoryPolicy{}, true, nil, "failed"},
		{nil, true, nil, "failed"},
		{nil, false, nil, "pending"},
		{nil, true, errors.New("unreachable"), "failed"},
	} {
		got := historyTarget("p", tc.reply, tc.running, tc.err)
		if got.State != tc.want || got.Project != "p" || (tc.want == "failed") != (got.Message != "") {
			t.Error(tc.want, got)
		}
	}
}
