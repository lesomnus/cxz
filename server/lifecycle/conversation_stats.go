package lifecycle

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"slices"
	"time"

	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// maxStatsAccounts is how many accounts one answer lists. A hub keeps at most 64
// for a person.
const maxStatsAccounts = 256

func (s SessionServer) ConversationStats(ctx context.Context, r *resource.ConversationStatsRequest) (*resource.ConversationStatsReply, error) {
	now := time.Now().UnixMilli()
	to := r.GetToMs()
	if to == 0 {
		to = now
	}
	from := r.GetFromMs()
	if from == 0 {
		from = to - int64(30*24*time.Hour/time.Millisecond)
	}
	if from < 0 || to <= from || to-from > int64(366*24*time.Hour/time.Millisecond) || boolCount(r.HasProject(), r.HasSession(), r.HasAccount()) > 1 {
		return nil, status.Error(codes.InvalidArgument, "provide at most one scope and a positive time range of at most 366 days")
	}
	if r.GetByAccount() && (r.HasProject() || r.HasSession() || r.HasAccount()) {
		return nil, status.Error(codes.InvalidArgument, "by_account answers for every account; leave out the scope")
	}
	if err := s.ensureSnapshot(ctx); err != nil {
		return nil, err
	}
	// Usage is collected by the managed telemetry store and nowhere else. When
	// it cannot answer -- a Manager without the store, one still bringing it
	// up, or one whose store failed -- usage is unavailable, not recomputed from
	// conversation history: a second path would disagree with the first about
	// what an account spent. See docs/managed-telemetry.md.
	if r.GetByAccount() {
		return s.statsByAccount(ctx, from, to)
	}
	analytics, ok := s.shared.runtime.(interface {
		TelemetryStats(context.Context, string, string, int64, int64) (*resource.ConversationStatsReply, bool, error)
	})
	if !ok {
		return nil, unavailableStats()
	}
	scope, id := "", ""
	if r.HasSession() {
		v, err := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: r.GetSession(), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			return nil, err
		}
		scope, id = "session", hex.EncodeToString(v.GetId())
	} else if r.HasProject() {
		v, err := s.Next().Project().Get(ctx, resource.ProjectGetRequest_builder{Ref: r.GetProject(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			return nil, err
		}
		scope, id = "project", hex.EncodeToString(v.GetId())
	} else if r.HasAccount() {
		v, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: r.GetAccount(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			return nil, err
		}
		scope, id = "account", hex.EncodeToString(v.GetId())
	}
	result, enabled, err := analytics.TelemetryStats(ctx, scope, id, from, to)
	if !enabled {
		return nil, unavailableStats()
	}
	return result, err
}

// statsByAccount answers for all accounts at once. One without usage is listed as
// well: that it has none is an answer, and only here can it be told from an
// account that was not listed.
func (s SessionServer) statsByAccount(ctx context.Context, from, to int64) (*resource.ConversationStatsReply, error) {
	analytics, ok := s.shared.runtime.(interface {
		TelemetryAccountStats(context.Context, int64, int64) (*resource.ConversationStatsReply, bool, error)
	})
	if !ok {
		return nil, unavailableStats()
	}
	result, enabled, err := analytics.TelemetryAccountStats(ctx, from, to)
	if !enabled {
		return nil, unavailableStats()
	}
	if err != nil {
		return nil, err
	}
	list := result.GetAccounts()
	used := map[string]*resource.ConversationStatsAccount{}
	for _, v := range list {
		used[string(v.GetAccount().GetId())] = v
	}
	for after := ""; ; {
		page, err := s.Next().Account().List(ctx, resource.AccountListRequest_builder{Size: 200, After: after}.Build())
		if err != nil {
			return nil, err
		}
		for _, account := range page.GetItems() {
			if v := used[string(account.GetId())]; v != nil {
				v.SetAccount(account)
				continue
			}
			list = append(list, resource.ConversationStatsAccount_builder{Account: account, Total: resource.ConversationStatsValues_builder{}.Build()}.Build())
		}
		if after = page.GetNext(); after == "" {
			break
		}
	}
	slices.SortFunc(list, func(a, b *resource.ConversationStatsAccount) int {
		has := func(v *resource.ConversationStatsAccount) int { return min(1, len(v.GetDays())) }
		return cmp.Or(cmp.Compare(has(b), has(a)), cmp.Compare(a.GetAccount().GetAlias(), b.GetAccount().GetAlias()), bytes.Compare(a.GetAccount().GetId(), b.GetAccount().GetId()))
	})
	if n := len(list) - maxStatsAccounts; n > 0 {
		list = list[:maxStatsAccounts]
		result.SetAccountsOmitted(uint32(n))
	}
	result.SetAccounts(list)
	result.SetByAccount(true)
	return result, nil
}

func unavailableStats() error {
	return status.Error(codes.Unavailable, "usage telemetry is unavailable on this server; retry once its telemetry store is running")
}

func boolCount(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}
