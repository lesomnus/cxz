package webui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"
	pdweb "github.com/lesomnus/payday/web"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rstr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/resource"
)

const accessTokensPath = "/hub/tokens"

var errCredential = errors.New("invalid or expired roster credential")

// interactive are the calls that put a person at a terminal, or an editor, on
// somebody's machine. A browser has them and a token does not. They are refused
// here and not only by who calls: a token may be anywhere.
var interactive = map[string]bool{
	resource.ProjectService_Terminal_FullMethodName:       true,
	resource.ProjectService_SessionLogin_FullMethodName:   true,
	resource.ProjectService_AuxiliaryLogin_FullMethodName: true,
	resource.ProjectService_Editor_FullMethodName:         true,
	resource.ProjectService_EditorTunnel_FullMethodName:   true,
}

type accessTokenKey struct{}

// tokenSession is what a request that showed an access token is made under. It
// takes the place of a session of the browser's.
func tokenSession(r *http.Request) (browserSession, bool) {
	s, ok := r.Context().Value(accessTokenKey{}).(browserSession)
	return s, ok
}

// tokenUses are the requests under way that showed an access token, so that
// they end with it.
type tokenUses struct {
	// Hold a read lock only through admission. Revocations wait until all
	// earlier admissions are visible, never until their streams finish.
	admission sync.RWMutex
	mu        sync.Mutex
	open      map[*tokenUse]struct{}
}

type tokenUse struct {
	token, user uuid.UUID
	check       func(context.Context) bool
	cancel      context.CancelFunc
}

func (u *tokenUses) end(which func(*tokenUse) bool) {
	u.admission.Lock()
	defer u.admission.Unlock()
	u.mu.Lock()
	defer u.mu.Unlock()

	for v := range u.open {
		if which(v) {
			v.cancel()
		}
	}
}

// accessTokenRoute reports what a program may ask with a token: which nodes and
// connections there are, and calls to them. It goes by the path as it arrived,
// and by a list of what is taken, so that whatever is added to the hub is
// refused until it is added here.
func accessTokenRoute(r *http.Request) bool {
	path := r.URL.Path
	if path == nodesPath || path == updatesPath {
		return r.Method == http.MethodGet
	}
	if _, rest, ok := splitConnection(path); ok {
		path = rest
	}
	return r.Method == http.MethodPost && streamRPCPath.MatchString(path) && !interactive[path] && (pdweb.Rpc(r) || path == connectionListPath)
}

// Each open call ends on expiry, revocation, or a change to the grants
// that permitted it. Network calls never hold the registry lock.
func (u *tokenUses) revalidate(ctx context.Context, id uuid.UUID) {
	u.admission.Lock()
	u.mu.Lock()
	var active []*tokenUse
	for use := range u.open {
		if use.user == id {
			active = append(active, use)
		}
	}
	u.mu.Unlock()
	u.admission.Unlock()
	for _, use := range active {
		if !use.check(ctx) {
			use.cancel()
		}
	}
}

func programMethod(path string) string {
	if _, rest, ok := splitConnection(path); ok {
		path = rest
	}
	switch path {
	case nodesPath:
		return nodesMethod
	case updatesPath:
		return updatesMethod
	}
	return path
}

type credential struct {
	holder, key, node uuid.UUID
	issued, expires   time.Time
	grant             reach.Reach
}

func (m *members) credential(ctx context.Context, value string) (credential, error) {
	var none credential
	d := m.directory
	if d == nil {
		return none, errCredential
	}
	if !strings.HasPrefix(value, attach.AccessTokenPrefix) {
		return m.device(ctx, value)
	}
	owner, err := d.tenants.One(ctx)
	if err != nil {
		return none, err
	}
	as, err := d.tenants.Roster(ctx, owner.Id)
	if err != nil {
		return none, err
	}
	as, cancel := context.WithTimeout(as, 5*time.Second)
	defer cancel()
	v, err := pdpb.NewTokenServiceClient(d.conn).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: value}.Build())
	if status.Code(err) == codes.NotFound {
		return none, errCredential
	}
	if err != nil {
		return none, err
	}
	grant := v.GetGrant()
	tenant, err := pdid.From(v.GetTenantId())
	if err != nil || tenant != owner.Id || !grant.GetAnyTenant() || !grant.GetAnySet() {
		return none, errCredential
	}
	holder, err := pdid.From(v.GetId())
	if err != nil {
		return none, errCredential
	}
	key, err := pdid.From(v.GetCredentialId())
	if err != nil {
		return none, errCredential
	}
	// Introspection answers whether the key is active. The hub additionally
	// enforces the holder's sign-out epoch against the key's original issue
	// time. Looking up the key via the relay also checks its app and owner.
	keyCtx := context.WithValue(ctx, keyOwner{}, uuid.UUID(holder))
	record, err := d.keys.ApiKeys().Get(keyCtx, rstr.ApiKeyGetRequest_builder{
		Ref:    rstr.ApiKeyRef_builder{Id: key.Bytes()}.Build(),
		Select: rstr.ApiKeySelect_builder{DateCreated: proto.Bool(true), DateRevoked: proto.Bool(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return none, errCredential
	}
	if err != nil {
		return none, err
	}
	if !record.GetDateCreated().IsValid() || record.HasDateRevoked() {
		return none, errCredential
	}
	c := credential{holder: uuid.UUID(holder), key: uuid.UUID(key), issued: record.GetDateCreated().AsTime(), grant: reach.Reach{Everywhere: grant.GetActions()}}
	if grant.GetAnyAction() {
		c.grant.Everywhere = []string{"/*.*/*"}
	}
	if end := v.GetDateExpired(); end != nil {
		if !end.IsValid() || !end.AsTime().After(time.Now()) {
			return none, errCredential
		}
		c.expires = end.AsTime()
	}
	if v.GetScope() != "" {
		raw, ok := strings.CutPrefix(v.GetScope(), "node:")
		if !ok {
			return none, errCredential
		}
		c.node, err = uuid.Parse(raw)
		if err != nil || c.node == uuid.Nil {
			return none, errCredential
		}
	}
	return c, nil
}

// Hydra signs access and ID tokens with the same keys. The API audience,
// OAuth client and access-token claims must all match before using sub.
func (m *members) device(ctx context.Context, value string) (credential, error) {
	cfg := m.config.Roster
	if cfg.Audience == "" || strings.Count(value, ".") != 2 {
		return credential{}, errCredential
	}
	p, err := m.oidc.discover(ctx)
	if err != nil {
		return credential{}, err
	}
	ctx = metadata.NewIncomingContext(oidc.ClientContext(ctx, m.oidc.client), metadata.Pairs(auth.Header, "Bearer "+value))
	var claim authoidc.AccessClaims
	verifier := authoidc.UntypedAccessVerifier(p.Verifier(&oidc.Config{ClientID: cfg.Audience}), cfg.Audience, func(ctx context.Context, t *oidc.IDToken) (auth.Identity, error) {
		var e error
		claim, e = authoidc.ReadAccess(t, cfg.Audience)
		if e != nil {
			return auth.Identity{}, e
		}
		return authoidc.Subject(ctx, t)
	})
	_, err = verifier.Handle(ctx)
	if errors.Is(err, auth.ErrUnavailable) {
		return credential{}, err
	}
	if err != nil || claim.ClientId != cfg.CLIClientID {
		return credential{}, errCredential
	}
	holder, err := pdid.Parse(claim.Subject)
	if err != nil {
		return credential{}, errCredential
	}
	// Refreshing an access token does not move the authentication time.
	began := claim.DateAuthenticated
	if began.IsZero() {
		began = claim.DateIssued
	}
	return credential{holder: uuid.UUID(holder), issued: began, expires: claim.DateExpired, grant: reach.Reach{Everywhere: []string{"/*.*/*"}}}, nil
}

// The browser-only routes remain closed to every program, even one whose
// owner has the administrator role. Proxies may send unrelated credentials.
func (a *browserAuth) byAccessToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := attach.Bearer(r)
		m := a.members
		if attachedRequest(r) || (!strings.HasPrefix(value, attach.AccessTokenPrefix) && !(m.directory != nil && strings.Count(value, ".") == 2)) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !a.fromOrigin(r) {
			http.Error(w, "origin refused", 403)
			return
		}
		if m.tokens.blocked(r) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many refused access tokens; wait a minute", 429)
			return
		}
		m.uses.admission.RLock()
		release := sync.OnceFunc(m.uses.admission.RUnlock)
		defer release()
		c, err := m.credential(r.Context(), value)
		if !accessTokenRoute(r) {
			release()
			a.refuseProgram(w, r, c, err)
			return
		}
		if errors.Is(err, errCredential) {
			m.tokens.addOnce(r, value)
			http.Error(w, "access token refused; it is wrong, expired or was revoked", 401)
			return
		}
		if err != nil {
			http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
			return
		}
		method := programMethod(r.URL.Path)
		rights, err := m.permissions(r.Context(), c.holder, c.issued)
		if errors.Is(err, errSuspended) || err == nil && (!rights.Covers(method) || !c.grant.Covers(method)) {
			http.Error(w, "access token refused for this method", 403)
			return
		}
		if err != nil {
			http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
			return
		}
		// First access may be from the CLI before the holder has used the browser.
		user, err := m.store.User(r.Context(), c.holder)
		if errors.Is(err, hubstore.ErrNotFound) {
			user, err = m.store.SignIn(r.Context(), hubstore.SignIn{ID: c.holder, Issued: c.issued})
		}
		if err != nil {
			http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
			return
		}
		user.Admin = c.node == uuid.Nil && rights.Covers(adminMethod) && c.grant.Covers(adminMethod)
		user.NodeScope = c.node
		user.Issued = c.issued
		session, done := m.uses.track(r.Context(), user, c, rights, func(ctx context.Context) bool {
			again, err := m.credential(ctx, value)
			if err != nil || again.key != c.key || again.holder != c.holder || again.node != c.node || !again.grant.Covers(method) {
				return false
			}
			allowed, err := m.permissions(ctx, c.holder, c.issued)
			return err == nil && allowed.Covers(method) && (!user.Admin || allowed.Covers(adminMethod) && again.grant.Covers(adminMethod))
		})
		defer done()
		release()
		if a.hub.suspension(user.ID) != "" {
			http.Error(w, "the owner of this token is suspended", 403)
			return
		}
		r = r.Clone(context.WithValue(r.Context(), accessTokenKey{}, session))
		r.Header.Del("Authorization")
		next.ServeHTTP(w, r)
	})
}

// Record refused host changes under the same node ID as browser calls.
func (a *browserAuth) refuseProgram(w http.ResponseWriter, r *http.Request, c credential, err error) {
	deny := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "an access token is not accepted for this; use the browser", 403)
	})
	if err != nil {
		deny.ServeHTTP(w, r)
		return
	}
	connection := ""
	asked := r
	if handle, rest, ok := splitConnection(r.URL.Path); ok {
		connection = strings.Trim(strconv.Quote(handle), `"`)
		asked = stripped(r.Clone(r.Context()), rest)
		if nodes, err := a.members.store.Nodes(r.Context()); err == nil {
			for _, node := range nodes {
				if node.Owner == c.holder && (handle == "@"+node.Name || handle == node.ID.String()) {
					connection = node.ID.String()
					break
				}
			}
		}
	}
	if changesHost(asked) || (connection == "" && startsUpdate(asked)) {
		who := "device of user " + c.holder.String()
		if c.key != uuid.Nil {
			who = "access token " + c.key.String() + " of user " + c.holder.String()
		}
		a.record(w, asked, connection, who, deny)
	} else {
		deny.ServeHTTP(w, r)
	}
}

func (uses *tokenUses) track(ctx context.Context, user hubstore.User, c credential, rights reach.Reach, check func(context.Context) bool) (browserSession, func()) {
	var cancel context.CancelFunc
	if c.expires.IsZero() {
		ctx, cancel = context.WithCancel(ctx)
	} else {
		ctx, cancel = context.WithDeadline(ctx, c.expires)
	}
	use := &tokenUse{token: c.key, user: user.ID, cancel: cancel, check: check}
	uses.mu.Lock()
	if uses.open == nil {
		uses.open = map[*tokenUse]struct{}{}
	}
	uses.open[use] = struct{}{}
	uses.mu.Unlock()
	return browserSession{ctx: ctx, cancel: cancel, user: user, grants: rights}, func() {
		cancel()
		uses.mu.Lock()
		delete(uses.open, use)
		uses.mu.Unlock()
	}
}

// fromOrigin reports a request that is addressed to this gateway, and does not
// say it comes from elsewhere.
func (a *browserAuth) fromOrigin(r *http.Request) bool {
	u, _ := url.Parse(a.origin)
	origin := r.Header.Get("Origin")
	return r.Host == u.Host && (origin == "" || origin == a.origin)
}

type accessTokenView struct {
	ID       uuid.UUID  `json:"id"`
	Name     string     `json:"name"`
	Created  time.Time  `json:"date_created"`
	Expires  *time.Time `json:"date_expires,omitempty"`
	LastUsed *time.Time `json:"date_last_used,omitempty"`
	Scope    string     `json:"scope,omitempty"`
	Allow    []string   `json:"allow,omitempty"`
}

// The relay scopes both the request and its response to this app and the
// signed-in holder. Only roster can issue a key, after the holder approves.
func (a *browserAuth) serveAccessTokens(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	d := a.members.directory
	if user.ID == hubstore.LocalOwner || d == nil {
		http.NotFound(w, r)
		return
	}
	ctx := context.WithValue(r.Context(), keyOwner{}, user.ID)
	w.Header().Set("Cache-Control", "no-store")
	rest := strings.TrimPrefix(r.URL.Path, accessTokensPath)
	switch {
	case (rest == "/begin" || rest == "/poll") && r.Method == http.MethodPost:
		http.StripPrefix(accessTokensPath, d.keys.Minting()).ServeHTTP(w, r.WithContext(ctx))
	case rest == "" && r.Method == http.MethodGet:
		out := []accessTokenView{}
		req := &rstr.ApiKeyListRequest{}
		for {
			page, err := d.keys.ApiKeys().List(ctx, req)
			if err != nil {
				http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
				return
			}
			for _, key := range page.GetItems() {
				if key.GetDateRevoked() != nil {
					continue
				}
				id, err := pdid.From(key.GetId())
				if err != nil {
					http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
					return
				}
				v := accessTokenView{ID: uuid.UUID(id), Name: cmp.Or(key.GetName(), key.GetAlias()), Scope: key.GetScope(), Allow: key.GetMethods(), Created: key.GetDateCreated().AsTime()}
				if t := key.GetDateExpired(); t != nil {
					end := t.AsTime()
					v.Expires = &end
				}
				if t := key.GetDateUsed(); t != nil {
					last := t.AsTime()
					v.LastUsed = &last
				}
				out = append(out, v)
			}
			if page.GetNext() == "" {
				break
			}
			req.SetAfter(page.GetNext())
		}
		writeJSON(w, map[string]any{"tokens": out})
	case r.Method == http.MethodDelete && strings.HasPrefix(rest, "/"):
		id, err := pdid.Parse(rest[1:])
		if err != nil {
			http.Error(w, "no such access token", 404)
			return
		}
		_, err = d.keys.ApiKeys().Revoke(ctx, rstr.ApiKeyRevokeRequest_builder{Ref: rstr.ApiKeyRef_builder{Id: id.Bytes()}.Build()}.Build())
		if status.Code(err) == codes.NotFound {
			http.Error(w, "no such access token", 404)
			return
		}
		if err != nil {
			http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
			return
		}
		a.members.uses.end(func(v *tokenUse) bool { return v.token == uuid.UUID(id) })
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", 405)
	}
}
