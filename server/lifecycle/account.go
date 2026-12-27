package lifecycle

import (
	"context"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"github.com/protobuf-orm/ent/dialect"
	entsql "github.com/protobuf-orm/ent/dialect/sql"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type AccountServer struct {
	Layer
	resource.AccountServiceServer
}

type accountAuthentication interface {
	AccountStatus(context.Context, string, string, string) (accounts.AuthStatus, error)
	LogoutAccount(context.Context, string, string, string) error
}

func authStatus(out accounts.AuthStatus) *resource.AccountAuthStatus {
	state := map[string]resource.AccountAuthStatus_State{
		"ready":          resource.AccountAuthStatus_STATE_READY,
		"login_required": resource.AccountAuthStatus_STATE_LOGIN_REQUIRED,
		"session_scoped": resource.AccountAuthStatus_STATE_SESSION_SCOPED,
		"busy":           resource.AccountAuthStatus_STATE_BUSY,
	}[out.State]
	var added *timestamppb.Timestamp
	if !out.Added.IsZero() {
		added = timestamppb.New(out.Added)
	}
	return resource.AccountAuthStatus_builder{State: &state, Scope: &out.Scope, CredentialPresent: &out.CredentialPresent, VendorVerified: ptr(false), CanLogin: &out.CanLogin, CanLogout: &out.CanLogout, Message: &out.Message, DateAdded: added}.Build()
}

func (s AccountServer) Status(ctx context.Context, ref *resource.AccountRef) (*resource.AccountAuthStatus, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil {
		return nil, err
	}
	account, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: ref, Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return nil, err
	}
	runtime, ok := s.shared.runtime.(accountAuthentication)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "account authentication status unavailable; update the Manager")
	}
	key, err := s.accountProfile(ctx, account)
	if err != nil {
		return nil, err
	}
	out, err := runtime.AccountStatus(ctx, key, account.GetAgent(), account.GetAuthBackend())
	if err != nil {
		return nil, err
	}
	if account.GetRetired() {
		// What is saved is still said; only the way to a new login is closed.
		out.CanLogin, out.Message = false, "Account retired. Restore it to log in."
	}
	return authStatus(out), nil
}

func (s AccountServer) Logout(ctx context.Context, ref *resource.AccountRef) (*resource.AccountAuthStatus, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil {
		return nil, err
	}
	account, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: ref, Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return nil, err
	}
	runtime, ok := s.shared.runtime.(accountAuthentication)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "account logout unavailable; update the Manager")
	}
	key, err := s.accountProfile(ctx, account)
	if err != nil {
		return nil, err
	}
	if err := runtime.LogoutAccount(ctx, key, account.GetAgent(), account.GetAuthBackend()); err != nil {
		return nil, err
	}
	out, err := runtime.AccountStatus(ctx, key, account.GetAgent(), account.GetAuthBackend())
	if err != nil {
		return nil, err
	}
	return authStatus(out), nil
}

func (s Layer) Account() resource.AccountServiceServer { return AccountServer{s, s.Next().Account()} }
func accountRef(alias string) *resource.AccountRef {
	return resource.AccountRef_builder{Alias: &alias}.Build()
}

// Models and LoginInfo are about one account, so they belong to this service
// rather than to the project service, where they were `AuxModels` and
// `AuxLoginInfo`. See docs/plans/service-boundaries.md.
//
// Both read what an account authenticates as off the registered row instead of
// taking a caller's word for it, which is what keeps a request from naming one
// account and authenticating as another.
func (s AccountServer) Models(ctx context.Context, ref *resource.AccountRef) (*resource.AccountModels, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil {
		return nil, err
	}
	account, err := s.registered(ctx, ref)
	if err != nil {
		return nil, err
	}
	key, err := s.accountProfile(ctx, account)
	if err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.AuxModels(ctx, &api.AuxModelsInput{
		Account: key, Agent: account.GetAgent(), Backend: account.GetAuthBackend(),
	})
	if err != nil {
		return nil, err
	}
	reply := resource.AccountModels_builder{NeedsLogin: ptr(out.NeedsLogin)}
	for _, m := range out.Models {
		reply.Models = append(reply.Models, resource.AccountModel_builder{
			Id: &m.Id, ResolvedId: &m.ResolvedId, Name: &m.Name,
			Efforts: m.Efforts, DefaultEffort: &m.DefaultEffort, Default: &m.Default,
		}.Build())
	}
	return reply.Build(), nil
}

func (s AccountServer) LoginInfo(ctx context.Context, ref *resource.AccountRef) (*resource.AccountLoginInfo, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil {
		return nil, err
	}
	account, err := s.registered(ctx, ref)
	if err != nil {
		return nil, err
	}
	// A central login runs in the Manager's container, out of reach of these
	// handlers, and this answer is what tells a client how to run it.
	if err := inUse(account); err != nil {
		return nil, err
	}
	key, err := s.accountProfile(ctx, account)
	if err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.AuxLoginInfo(ctx, &api.AuxLoginInfoInput{
		Account: key, Agent: account.GetAgent(), Backend: account.GetAuthBackend(),
	})
	if err != nil {
		return nil, err
	}
	return resource.AccountLoginInfo_builder{
		Owner: ptr(out.Owner), Account: ptr(out.Account),
		Agent: ptr(out.Agent), Backend: ptr(out.Backend),
	}.Build(), nil
}

// registered reads the whole row a ref names. A ref naming nothing is refused
// here rather than reaching the runtime as an empty account.
func (s AccountServer) registered(ctx context.Context, ref *resource.AccountRef) (*resource.Account, error) {
	if ref.GetAlias() == "" && len(ref.GetId()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "select a registered account")
	}
	return s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{
		Ref: ref, Select: resource.AccountSelect_builder{All: ptr(true)}.Build(),
	}.Build())
}

func (s AccountServer) Add(ctx context.Context, r *resource.AccountAddRequest) (*resource.Account, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if err := s.effect(); err != nil {
		return nil, err
	}
	if r.HasId() || r.HasDateCreated() {
		return nil, closed()
	}
	if err := accounts.Validate(r.GetAlias(), r.GetAgent()); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	backend, err := accounts.Select(r.GetAgent(), r.GetAuthBackend())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if r.HasProfileKey() {
		if err := accounts.ValidateProfileKey(r.GetProfileKey()); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	name := r.GetName()
	if name == "" {
		name = r.GetAlias()
	}
	if err := validName(name); err != nil {
		return nil, err
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	key := r.GetProfileKey()
	if r.HasProfileKey() {
		if a, err := s.keyedAccount(ctx, key, r.GetAgent(), backend.Info().ID); a != nil || err != nil {
			return a, err
		}
	} else if key, err = s.newAccountProfile(ctx, r.GetAlias()); err != nil {
		return nil, err
	}
	driver, tx, err := dialect.BeginTx(ctx, entsql.OpenDB(dialect.SQLite, s.shared.db))
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	store, err := enttx.Rebind(s.Next(), driver)
	if err != nil {
		return nil, err
	}
	// A pin may arrive with the account. That is how the same account is made
	// to exist on another connection: the alias and what provider account it
	// means travel together, so a login there is measured against the same one
	// from its first attempt rather than pinning whatever it happened to reach.
	// Nothing else about an account crosses -- a credential never does.
	//
	// Carried at creation rather than patched after it, so there is no moment
	// where the account exists unpinned and a login could claim it.
	identity := r.GetLoginIdentity()
	a, err := store.Account().Add(ctx, resource.AccountAddRequest_builder{Id: resourceID(9, key), Alias: r.GetAlias(), Name: name, Desc: r.GetDesc(), Agent: r.GetAgent(), AuthBackend: backend.Info().ID, LoginIdentity: &identity, ProfileKey: &key, Retired: ptr(r.GetRetired())}.Build())
	if err != nil {
		return nil, err
	}
	if err = driver.Exec(ctx, `INSERT INTO account_runtime_identity(account_id,profile_key) VALUES(?,?)`, []any{projectid.String(a.GetId()), key}, nil); err != nil {
		return nil, err
	}
	return a, tx.Commit()
}
func (s AccountServer) Patch(ctx context.Context, r *resource.AccountPatchRequest) (*resource.Account, error) {
	if r.GetDateUpdatedForce() || !r.HasDateUpdated() {
		return nil, closed()
	}
	if err := s.effect(); err != nil {
		return nil, err
	}
	if r.HasName() {
		if err := validName(r.GetName()); err != nil {
			return nil, err
		}
	}
	s.shared.transition.Lock()
	defer s.shared.transition.Unlock()
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	a, err := s.registered(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	if r.HasAlias() {
		if err := accounts.Validate(r.GetAlias(), a.GetAgent()); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	key, err := s.accountProfile(ctx, a)
	if err != nil {
		return nil, err
	}
	if r.HasAuthBackend() && r.GetAuthBackend() != a.GetAuthBackend() {
		if err := s.changesLogin(ctx, a, key, r); err != nil {
			return nil, err
		}
	}
	r.SetRef(resource.AccountRef_builder{Id: a.GetId()}.Build())
	return s.AccountServiceServer.Patch(ctx, r)
}

// changesLogin prepares an account to log in another way. Its sessions follow
// at their next start: see followAccount.
//
// The token of an account that is to log in per session is removed first: it is
// good for a year, and whoever asks for this wants no such thing supplied.
func (s AccountServer) changesLogin(ctx context.Context, a *resource.Account, key string, r *resource.AccountPatchRequest) error {
	if !accounts.ChoosesLogin(a.GetAgent()) {
		return status.Errorf(codes.InvalidArgument, "how a %s account logs in is fixed", a.GetAgent())
	}
	if _, err := accounts.Resolve(a.GetAgent(), r.GetAuthBackend()); err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	if !a.GetDateUpdated().AsTime().Equal(r.GetDateUpdated().AsTime()) {
		// The store says so too, but only once the token is gone.
		return status.Error(codes.FailedPrecondition, "the account was changed meanwhile; read it again")
	}
	// A project runtime keeps no token; it is told of the change by the Manager.
	if !s.shared.manager || a.GetAuthBackend() != accounts.BrokeredAccessToken {
		return nil
	}
	runtime, ok := s.shared.runtime.(accountAuthentication)
	if !ok {
		return status.Error(codes.Unimplemented, "account logout unavailable; update the Manager")
	}
	return runtime.LogoutAccount(ctx, key, a.GetAgent(), a.GetAuthBackend())
}

func (s AccountServer) Apply(context.Context, *resource.AccountApplyRequest) (*resource.Account, error) {
	return nil, closed()
}

// A pin may be supplied, and is when an account arrives with a conversation
// from another connection. Without one this creates an account pinned to
// nothing, which is right for the paths that recover an account from a session
// that already mentions it -- and wrong for an arriving conversation, whose
// first login would then pin whichever provider account it reached.
func (s Layer) ensureAccount(ctx context.Context, alias, agent, backend string, pin ...string) error {
	if alias == "" {
		return nil
	}
	if _, err := accounts.Resolve(agent, backend); err != nil {
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	identity := ""
	if len(pin) > 0 {
		identity = pin[0]
	}
	v, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: runtimeAccountRef(alias), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		_, err = s.Next().Account().Add(ctx, resource.AccountAddRequest_builder{Id: resourceID(9, alias), Alias: alias, Name: alias, Agent: agent, AuthBackend: backend, LoginIdentity: &identity, ProfileKey: &alias}.Build())
		return err
	}
	if err != nil {
		return err
	}
	if !accounts.SameAccount(v.GetAgent(), v.GetAuthBackend(), agent, backend) {
		return status.Error(codes.FailedPrecondition, "account agent mismatch")
	}
	if identity == "" || v.GetLoginIdentity() == identity {
		return nil
	}
	if v.GetLoginIdentity() != "" {
		// The one case that cannot be settled here: this connection's account
		// of that name is a different provider account. Saying so is better
		// than placing a conversation on a login it did not come from.
		return status.Error(codes.FailedPrecondition, "this connection's account "+alias+" is a different provider account; unpin it there or choose another account")
	}
	_, err = s.Next().Account().Patch(ctx, resource.AccountPatchRequest_builder{
		Ref: runtimeAccountRef(alias), LoginIdentity: &identity, DateUpdated: v.GetDateUpdated(),
	}.Build())
	return err
}
