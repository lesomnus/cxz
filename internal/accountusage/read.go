// Package accountusage adds up what accounts used over several installations.
// Nobody but the caller does: a hub and its nodes' gateways keep no usage. The
// browser has the same rules in ts/src/features/activity/usage-aggregate.ts.
package accountusage

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/resource"
)

// Usage is what one account used on one installation.
type Usage struct {
	Account *resource.Account
	Total   *resource.ConversationStatsValues
	Days    []*resource.ConversationStatsDay
	// Err is why it is not known, and then there is no total.
	Err error
}

// Answer is what one connection said.
type Answer struct {
	Connection string
	// Installation is what the installation calls itself. It is empty from one
	// that has no such id, and Unidentified is one that did not say.
	Installation string
	Unidentified bool
	// Hub is the hub this is a node of, and Kept the profile keys of the accounts
	// that hub keeps there. Kept is nil where that is not known.
	Hub  string
	Kept []string
	// Err is why nothing at all is known of its accounts.
	Err      error
	Accounts []Usage
	// Omitted is how many accounts it has besides those it listed.
	Omitted int
}

// A Manager from before by_account is asked for each account by itself.
const (
	asksAtOnce      = 4
	identityTimeout = 10 * time.Second
)

// Read asks one installation for the usage of all of its accounts. The rest of
// the answer is the caller's to say.
func Read(ctx context.Context, conn grpc.ClientConnInterface, from, to time.Time) Answer {
	// Which installation it is matters also of one that reports no usage: another
	// connection may lead to it and do.
	identified := make(chan Answer, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, identityTimeout)
		defer cancel()
		v, err := resource.NewInstallationServiceClient(conn).Version(ctx, &resource.EngineRequest{})
		identified <- Answer{Installation: v.GetInstallationId(), Unidentified: err != nil && status.Code(err) != codes.Unimplemented}
	}()
	a := read(ctx, conn, from, to)
	who := <-identified
	a.Installation, a.Unidentified = who.Installation, who.Unidentified
	return a
}

func read(ctx context.Context, conn grpc.ClientConnInterface, from, to time.Time) (a Answer) {
	sessions := resource.NewSessionServiceClient(conn)
	fromMS, toMS, byAccount := from.UnixMilli(), to.UnixMilli(), true
	reply, err := sessions.ConversationStats(ctx, resource.ConversationStatsRequest_builder{FromMs: &fromMS, ToMs: &toMS, ByAccount: &byAccount}.Build())
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			err = status.Error(codes.Unimplemented, "this version of cxz does not report usage; update it")
		}
		a.Err = err
		return a
	}
	if reply.GetByAccount() {
		a.Omitted = int(reply.GetAccountsOmitted())
		for _, v := range reply.GetAccounts() {
			a.Accounts = append(a.Accounts, usage(v.GetAccount(), v.GetTotal(), v.GetDays()))
		}
		return a
	}
	accounts := resource.NewAccountServiceClient(conn)
	for after := ""; ; {
		page, err := accounts.List(ctx, resource.AccountListRequest_builder{Size: 200, After: after}.Build())
		if err != nil {
			return Answer{Err: err}
		}
		for _, v := range page.GetItems() {
			a.Accounts = append(a.Accounts, Usage{Account: v})
		}
		if after = page.GetNext(); after == "" {
			break
		}
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, asksAtOnce)
	for i := range a.Accounts {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			v := &a.Accounts[i]
			one, err := sessions.ConversationStats(ctx, resource.ConversationStatsRequest_builder{FromMs: &fromMS, ToMs: &toMS, Account: resource.AccountRef_builder{Id: v.Account.GetId()}.Build()}.Build())
			if err != nil {
				v.Err = err
				return
			}
			*v = usage(v.Account, one.GetTotal(), one.GetDays())
		})
	}
	wg.Wait()
	return a
}

func usage(account *resource.Account, total *resource.ConversationStatsValues, days []*resource.ConversationStatsDay) Usage {
	if account == nil {
		account = &resource.Account{}
	}
	if total == nil {
		// Nothing said is not zero.
		return Usage{Account: account, Err: errors.New("the answer has no usage in it")}
	}
	return Usage{Account: account, Total: total, Days: days}
}

func omitted(n int) error { return fmt.Errorf("it has %d more accounts than it lists", n) }
