package webui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/resource"
)

// heldAccount is an account a node has, and what the node says of its login, ""
// while that was not told. No login itself ever comes here.
type heldAccount struct {
	*resource.Account
	login string
	// asked is whether the node was asked about the login since the account is in
	// use there, whatever came of it.
	asked bool
}

func (v heldAccount) state() hubstore.AccountState {
	if v.Account == nil {
		return hubstore.AccountState{}
	}
	return hubstore.AccountState{Alias: v.GetAlias(), Name: v.GetName(), Desc: v.GetDesc(), Agent: v.GetAgent(), AuthBackend: v.GetAuthBackend(), LoginIdentity: v.GetLoginIdentity(), Retired: v.GetRetired()}
}

type accountReport = nodeReport[heldAccount]

// accountWorker brings the accounts a node's owner keeps at this hub to the node:
// what describes them, and whether they are in use. Logging in is the node's own
// business, and the hub neither starts one nor carries one over.
//
// It never erases an account. On a node that takes every session of the account
// with it, so one that is removed at the hub is retired there instead.
type accountWorker struct {
	kindWorker[heldAccount]
	api nodeAccountsClient
	// owners wakes the workers of the owner's nodes.
	owners func()
}

func newAccountWorker(w *nodeWorker, owners func()) *accountWorker {
	a := &accountWorker{api: newNodeAccountsClient(w.node), owners: owners}
	a.kindWorker = kindWorker[heldAccount]{nodeWorker: w, what: "accounts", list: a.list, settleAll: a.settleAll}
	return a
}

// list is what the node has, with what it said of the logins before until it is
// asked again.
func (w *accountWorker) list(ctx context.Context) ([]heldAccount, error) {
	all, err := w.api.list(ctx)
	if err != nil {
		return nil, err
	}
	before := map[string]heldAccount{}
	for _, v := range w.last().holds {
		before[v.GetProfileKey()] = v
	}
	holds := make([]heldAccount, 0, len(all))
	for _, v := range all {
		last := before[v.GetProfileKey()]
		holds = append(holds, heldAccount{v, last.login, last.asked})
	}
	return holds, nil
}

// settleAll brings every account of the owner's to the node.
func (w *accountWorker) settleAll(ctx context.Context, holds []heldAccount, asked bool) (again bool, err error) {
	all, err := w.store.Accounts(ctx, w.node.owner)
	if err != nil {
		return false, err
	}
	records, err := w.store.NodeAccounts(ctx, w.node.owner)
	if err != nil {
		return false, err
	}
	known := map[uuid.UUID]hubstore.NodeAccount{}
	for _, st := range records {
		if st.Node == w.node.ID {
			known[st.Account] = st
		}
	}
	resend := map[uuid.UUID]bool{}
	for _, v := range all {
		st := known[v.ID]
		resend[v.ID] = asked || st.Status != hubstore.StatusFailed || st.Revision != v.Revision || time.Since(st.Updated) > mirrorRefusedFor
	}
	pass := &accountPass{accountWorker: w, held: map[string]heldAccount{}, hubs: map[string]hubstore.Account{}, empty: len(holds) == 0}
	for _, v := range holds {
		pass.held[v.GetProfileKey()] = v
	}
	for _, v := range all {
		pass.hubs[v.Key] = v
	}
	// One account may be waiting for the alias another is about to give up. So
	// those are tried again for as long as any of the others got somewhere.
	for left := all; len(left) > 0; {
		var blocked []hubstore.Account
		for _, account := range left {
			st, ok := known[account.ID]
			if !ok {
				st = hubstore.NodeAccount{Node: w.node.ID, Account: account.ID}
			}
			p := &settlingAccount{accountPass: pass, account: account, was: st, st: st, resend: resend[account.ID]}
			switch err := p.settle(ctx); {
			case err == nil:
			case errors.Is(err, errAliasInUse):
				blocked = append(blocked, account)
			case moved(err), errors.Is(err, hubstore.ErrNoAccount):
				again = true
			default:
				return again, err
			}
			known[account.ID] = p.was
		}
		if len(blocked) == len(left) {
			break
		}
		left = blocked
	}
	return again, w.askLogins(ctx, pass)
}

// askLogins has the report say how the node stands with the logins of what is in
// use there. Not being told is no trouble: it is shown and decides nothing.
func (w *accountWorker) askLogins(ctx context.Context, pass *accountPass) error {
	for _, key := range slices.Sorted(maps.Keys(pass.held)) {
		v := pass.held[key]
		if _, ok := pass.hubs[key]; !ok {
			continue
		}
		login, asked := "", !v.GetRetired()
		if asked {
			var err error
			if login, err = w.api.login(ctx, v.GetId()); err != nil && w.over(ctx) {
				return err
			}
		}
		if login != v.login || asked != v.asked {
			v.login, v.asked = login, asked
			pass.holds(v)
		}
	}
	return nil
}

// accountPass is what one pass goes by, and follows what it does itself.
type accountPass struct {
	*accountWorker
	// held is what the node has, by profile key.
	held map[string]heldAccount
	hubs map[string]hubstore.Account
	// empty is a node that listed no account, so that its Manager may be one that
	// does not know of profile keys.
	empty bool
}

// holds says what the node has under this key now, in the pass and in the report.
func (p *accountPass) holds(now heldAccount) {
	key := now.GetProfileKey()
	p.held[key] = now
	p.found(func(r *accountReport) {
		// Another slice, since the one there may be being read.
		next := slices.DeleteFunc(slices.Clone(r.holds), func(v heldAccount) bool { return v.GetProfileKey() == key })
		r.holds = append(next, now)
	})
}

// errAliasInUse is an account whose alias another one of the hub's still has on
// the node.
var errAliasInUse = errors.New("the alias is still in use there")

// settlingAccount is one account at one node.
type settlingAccount struct {
	*accountPass
	account hubstore.Account
	// was is what is on record, and st what is to be.
	was, st hubstore.NodeAccount
	resend  bool
}

// stateOf is what a node has, for telling it from what the hub has. How a Claude
// account logs in is each node's own choice, so it is no difference.
func (p *settlingAccount) stateOf(held heldAccount) hubstore.AccountState {
	v := held.state()
	if v.AuthBackend != "" && accounts.SameAccount(v.Agent, v.AuthBackend, p.account.Agent, p.account.AuthBackend) {
		v.AuthBackend = p.account.AuthBackend
	}
	return v
}

// settle does what one account needs at one node. As with skills that follows
// from three states: what the hub has, what the hub last gave or sent the node,
// and what the node has. Accounts are the same when their profile key is; what
// they are called decides nothing, except that a node has each alias once.
func (p *settlingAccount) settle(ctx context.Context) error {
	node := p.held[p.account.Key]
	have := p.stateOf(node)
	if p.st.Status == hubstore.StatusKept {
		if p.st.Held == have {
			return nil
		}
		// Taking the decision back is about what is there by then.
		return p.set(ctx, hubstore.StatusKept, have, "")
	}
	erased := !p.account.Erased.IsZero()
	retire := erased || p.st.Excluded
	if node.Account == nil {
		if !retire {
			return p.add(ctx)
		}
		if !p.st.Given() && (p.st.Status == "" || p.st.Status == hubstore.StatusSynced) {
			return nil
		}
		// An account that is gone from there is as good as retired.
		p.st.Applied, p.st.Offered = hubstore.AccountState{}, hubstore.AccountState{}
		return p.set(ctx, hubstore.StatusSynced, hubstore.AccountState{}, "")
	}

	want := p.account.State()
	want.Retired = retire
	if erased && !p.st.Given() {
		return nil // What the node has, it never had from the hub.
	}
	if have.Agent != want.Agent || have.AuthBackend != want.AuthBackend {
		return p.set(ctx, hubstore.StatusConflict, have, "")
	}
	ours := p.ours(have, retire)
	if ours && want.LoginIdentity == "" && have.LoginIdentity != "" && have.LoginIdentity != p.st.Applied.LoginIdentity && have.LoginIdentity != p.st.Offered.LoginIdentity {
		// Somebody logged in there, and the account is bound to a provider account
		// since. It is the same one on every node.
		p.st.Revision = p.account.Revision
		if err := p.store.PinAccount(ctx, p.st, have); err != nil {
			return err
		}
		p.owners()
		return errHeldChanged
	}
	other, taken := p.named(want.Alias)
	if taken && retire {
		// Out of use it can as well keep the name it has there.
		want.Alias, taken = have.Alias, false
	}
	switch {
	case have == want && (ours || !retire):
		p.st.Applied, p.st.Offered = want, want
		return p.set(ctx, hubstore.StatusSynced, hubstore.AccountState{}, "")
	case !ours:
		return p.set(ctx, hubstore.StatusConflict, have, "")
	case taken:
		return p.blocked(ctx, other, have)
	case !p.resend:
		return nil
	}
	p.st.Applied = have // Whichever of the two it was, this is what it has now.
	if err := p.offer(ctx, want); err != nil {
		return err
	}
	now, err := p.api.patch(ctx, node.Account, have, want)
	if err != nil {
		return p.failed(ctx, err)
	}
	return p.answered(ctx, now, want)
}

// ours reports whether what the node has is what the hub gave it. A login adds a
// pin to it, which is nobody's edit unless it names another provider account than
// the one the hub knows. One the hub never gave the node, but with the same key
// and description, is the same account too.
func (p *settlingAccount) ours(have hubstore.AccountState, retire bool) bool {
	given := []hubstore.AccountState{p.st.Applied, p.st.Offered}
	if !p.st.Given() {
		given = []hubstore.AccountState{p.account.State()}
		if have.LoginIdentity == "" {
			given[0].LoginIdentity = ""
		}
	}
	for _, v := range given {
		if v == (hubstore.AccountState{}) {
			continue
		}
		if retire {
			// Retired there already is what is asked for.
			v.Retired = have.Retired
		}
		if v.LoginIdentity == "" && (p.account.LoginIdentity == "" || p.account.LoginIdentity == have.LoginIdentity) {
			v.LoginIdentity = have.LoginIdentity
		}
		if v == have {
			return true
		}
	}
	return false
}

// named finds another account than this one that has the alias on the node.
func (p *settlingAccount) named(alias string) (other heldAccount, ok bool) {
	for key, v := range p.held {
		if key != p.account.Key && v.GetAlias() == alias {
			return v, true
		}
	}
	return heldAccount{}, false
}

// blocked is an account that cannot be called what it is to be called, because
// another one is. If that one is the hub's too, it is about to be renamed. If not
// it is the node's own, which the hub does not rename.
func (p *settlingAccount) blocked(ctx context.Context, other heldAccount, have hubstore.AccountState) error {
	if sibling, ok := p.hubs[other.GetProfileKey()]; ok {
		if err := p.set(ctx, hubstore.StatusPending, hubstore.AccountState{}, fmt.Sprintf("the alias %s is still that of your account %s there", other.GetAlias(), sibling.Alias)); err != nil {
			return err
		}
		return errAliasInUse
	}
	return p.set(ctx, hubstore.StatusConflict, have, "")
}

func (p *settlingAccount) add(ctx context.Context) error {
	if other, taken := p.named(p.account.Alias); taken {
		return p.blocked(ctx, other, hubstore.AccountState{})
	}
	if !p.resend {
		return nil
	}
	if p.empty {
		if err := p.api.keyed(ctx); err != nil {
			return err
		}
		p.empty = false
	}
	want := p.account.State()
	if err := p.offer(ctx, want); err != nil {
		return err
	}
	now, err := p.api.add(ctx, p.account)
	switch {
	case err != nil:
		return p.failed(ctx, err)
	case now.GetProfileKey() != p.account.Key:
		return errNoProfileKeys
	case p.stateOf(heldAccount{Account: now}) != want:
		// Somebody else gave the node this key just now. It is for the next pass to
		// say what that is to the hub.
		return errHeldChanged
	}
	return p.answered(ctx, now, want)
}

// offer records what is about to be sent, since an answer can be lost after the
// node did what it was asked.
func (p *settlingAccount) offer(ctx context.Context, want hubstore.AccountState) error {
	p.st.Offered = want
	return p.set(ctx, hubstore.StatusPending, hubstore.AccountState{}, "")
}

func (p *settlingAccount) answered(ctx context.Context, now *resource.Account, want hubstore.AccountState) error {
	last := p.held[p.account.Key]
	held := heldAccount{now, last.login, last.asked}
	p.holds(held)
	if p.stateOf(held) != want {
		return p.failed(ctx, connect.NewError(connect.CodeInternal, errors.New("the node did not keep the account as it was sent")))
	}
	p.st.Applied = want
	return p.set(ctx, hubstore.StatusSynced, hubstore.AccountState{}, "")
}

func (p *settlingAccount) failed(ctx context.Context, err error) error {
	// A failed precondition is a version that is not the node's any more, or a key
	// that an account of another kind was given just now.
	if connect.CodeOf(err) == connect.CodeFailedPrecondition && !p.over(ctx) {
		return errHeldChanged
	}
	if other := p.refused(ctx, err); other != nil {
		return other
	}
	return p.set(ctx, hubstore.StatusFailed, hubstore.AccountState{}, brief(err))
}

// set records what was found, unless that is on record.
func (p *settlingAccount) set(ctx context.Context, status string, held hubstore.AccountState, message string) error {
	p.st.Status, p.st.Revision, p.st.Held, p.st.Error = status, p.account.Revision, held, message
	if p.st == p.was {
		return nil
	}
	st, err := p.store.RecordNodeAccount(ctx, p.st)
	if err == nil {
		p.was, p.st = st, st
	}
	return err
}

// nodeAccountsClient calls a node's Manager, as [nodeSkillsClient] does. There is
// no way in it to erase an account, to log in or to log out.
type nodeAccountsClient struct {
	listing  *connect.Client[resource.AccountListRequest, resource.AccountListResponse]
	adding   *connect.Client[resource.AccountAddRequest, resource.Account]
	patching *connect.Client[resource.AccountPatchRequest, resource.Account]
	asking   *connect.Client[resource.AccountRef, resource.AccountAuthStatus]
}

func newNodeAccountsClient(r *remote) nodeAccountsClient {
	client := nodeClient(r)
	at, limit := r.target.String(), connect.WithReadMaxBytes(maxNodeAnswer)
	return nodeAccountsClient{
		listing:  connect.NewClient[resource.AccountListRequest, resource.AccountListResponse](client, at+resource.AccountService_List_FullMethodName, limit),
		adding:   connect.NewClient[resource.AccountAddRequest, resource.Account](client, at+resource.AccountService_Add_FullMethodName, limit),
		patching: connect.NewClient[resource.AccountPatchRequest, resource.Account](client, at+resource.AccountService_Patch_FullMethodName, limit),
		asking:   connect.NewClient[resource.AccountRef, resource.AccountAuthStatus](client, at+resource.AccountService_Status_FullMethodName, limit),
	}
}

// maxNodeAccounts is where listing a node's accounts gives up. A node has no
// limit of its own.
const maxNodeAccounts = 2000

// errNoProfileKeys is a Manager from before profile keys. It takes one and makes
// an account of its own all the same, so it is not to be asked to.
var errNoProfileKeys = connect.NewError(connect.CodeUnimplemented, errors.New("the node's Manager does not know of profile keys"))

// list answers every account of the node's, each with its profile key.
func (c nodeAccountsClient) list(ctx context.Context) ([]*resource.Account, error) {
	var out []*resource.Account
	for after := ""; ; {
		res, err := call(ctx, c.listing, mirrorReadLimit, resource.AccountListRequest_builder{Size: 200, After: after}.Build())
		if err != nil {
			return nil, err
		}
		for _, v := range res.GetItems() {
			if v.GetProfileKey() == "" {
				return nil, errNoProfileKeys
			}
			out = append(out, v)
		}
		if after = res.GetNext(); after == "" {
			return out, nil
		}
		if len(out) >= maxNodeAccounts {
			return nil, connect.NewError(connect.CodeOutOfRange, fmt.Errorf("the node has more than %d accounts", maxNodeAccounts))
		}
	}
}

// keyed asks a Manager whether it knows of profile keys, for a node that has no
// account to tell by. An older one ignores the key and would make an account the
// hub could never take away again. So it is asked for something both refuse: a key
// that is not one, which the newer looks at first, for an account whose name is
// not one either.
func (c nodeAccountsClient) keyed(ctx context.Context) error {
	_, err := call(ctx, c.adding, mirrorReadLimit, resource.AccountAddRequest_builder{Alias: "probe", Name: "\n", Agent: "claude", ProfileKey: proto.String("-")}.Build())
	if connect.CodeOf(err) == connect.CodeInvalidArgument {
		if strings.Contains(brief(err), "profile key") {
			return nil
		}
		return errNoProfileKeys
	}
	if err == nil {
		return errNoProfileKeys
	}
	return err
}

func (c nodeAccountsClient) add(ctx context.Context, v hubstore.Account) (*resource.Account, error) {
	return call(ctx, c.adding, mirrorWriteLimit, resource.AccountAddRequest_builder{
		Alias: v.Alias, Name: v.Name, Desc: v.Desc, Agent: v.Agent, AuthBackend: v.AuthBackend, LoginIdentity: &v.LoginIdentity, ProfileKey: &v.Key,
	}.Build())
}

// patch changes what differs, provided the node still has what was seen there.
func (c nodeAccountsClient) patch(ctx context.Context, held *resource.Account, have, want hubstore.AccountState) (*resource.Account, error) {
	req := resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: held.GetId()}.Build(), DateUpdated: held.GetDateUpdated()}
	for _, f := range []struct {
		have, want string
		to         **string
	}{{have.Alias, want.Alias, &req.Alias}, {have.Name, want.Name, &req.Name}, {have.Desc, want.Desc, &req.Desc}, {have.LoginIdentity, want.LoginIdentity, &req.LoginIdentity}} {
		if f.have != f.want {
			*f.to = proto.String(f.want)
		}
	}
	if have.Retired != want.Retired {
		req.Retired = proto.Bool(want.Retired)
	}
	return call(ctx, c.patching, mirrorWriteLimit, req.Build())
}

// login is what the node says of an account's login: ready, login_required,
// session_scoped or busy, and "" for what this build does not know.
func (c nodeAccountsClient) login(ctx context.Context, id []byte) (string, error) {
	res, err := call(ctx, c.asking, mirrorReadLimit, resource.AccountRef_builder{Id: id}.Build())
	if err != nil {
		return "", err
	}
	switch res.GetState() {
	case resource.AccountAuthStatus_STATE_READY:
		return "ready", nil
	case resource.AccountAuthStatus_STATE_LOGIN_REQUIRED:
		return "login_required", nil
	case resource.AccountAuthStatus_STATE_SESSION_SCOPED:
		return "session_scoped", nil
	case resource.AccountAuthStatus_STATE_BUSY:
		return "busy", nil
	}
	return "", nil
}
