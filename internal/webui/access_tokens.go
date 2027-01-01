package webui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	pdweb "github.com/lesomnus/payday/web"
	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rstr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/resource"
)

const accessTokensPath = "/hub/tokens"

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

// accessTokenRoute reports what a program may ask with a token: whose it is,
// which nodes and connections there are, and calls to them. It goes by the path
// as it arrived, and by a list of what is taken, so that whatever is added to the
// hub is refused until it is added here.
func accessTokenRoute(r *http.Request) bool {
	path := r.URL.Path
	if path == nodesPath || path == updatesPath || path == statusPath {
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
	case statusPath:
		return useMethod
	}
	return path
}

type credential struct {
	holder, key, node uuid.UUID
	expires           time.Time
	grant             reach.Reach
}

// credential is who roster says a program is and what it may call: by an
// access token of the issuer's, or by a key of roster's for this app.
func (m *members) credential(ctx context.Context, value string) (credential, error) {
	var none credential
	d := m.directory
	if d == nil {
		return none, auth.ErrUnknownToken
	}
	id, err := d.callers.Handle(metadata.NewIncomingContext(ctx, metadata.Pairs(auth.Header, auth.BearerScheme+" "+value)))
	if err != nil {
		return none, err
	}
	owner, err := d.tenants.One(ctx)
	if err != nil {
		return none, fmt.Errorf("%w: %w", auth.ErrUnavailable, err)
	}
	// A grant within a part of a tenant names nothing that is here.
	if id.TenantId != owner.Id.String() || !id.Grant.AnyTenant() || !id.Grant.AnySet() {
		return none, auth.ErrUnknownToken
	}
	holder, err := pdid.Parse(id.Id)
	if err != nil {
		return none, err
	}
	c := credential{holder: uuid.UUID(holder), expires: id.DateExpired, grant: reach.Reach{Everywhere: id.Grant.Actions()}}
	if id.Grant.AnyAction() {
		c.grant.Everywhere = []string{"/*.*/*"}
	}
	if len(id.CredentialId) > 0 {
		key, err := pdid.From(id.CredentialId)
		if err != nil {
			return none, err
		}
		c.key = uuid.UUID(key)
	}
	if id.Scope != "" {
		raw, ok := strings.CutPrefix(id.Scope, "node:")
		if c.node, err = uuid.Parse(raw); !ok || err != nil || c.node == uuid.Nil {
			return none, auth.ErrUnknownToken
		}
	}
	return c, nil
}

// refuseCredential answers a program whose credential is not taken, with the
// reason beside the words, so that its command line can tell one that ended
// from a person who is not admitted.
func (m *members) refuseCredential(w http.ResponseWriter, r *http.Request, value string, err error) {
	says := "access token refused; it is wrong, expired or was revoked"
	// An error that is no status is a token that does not verify.
	code := status.Code(err)
	switch reason := attach.ReasonOf(err); {
	case errors.Is(err, auth.ErrUnavailable) || code != codes.Unauthenticated && code != codes.Unknown || r.Context().Err() != nil:
		http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
		return
	case reason.Domain == relying.Domain:
		w.Header().Set(attach.ReasonHeader, reason.String())
		says = status.Convert(err).Message()
	default:
		m.tokens.addOnce(r, value)
		w.Header().Set(attach.ReasonHeader, attach.Reason{Domain: pderr.Domain, Reason: string(pderr.UnknownToken)}.String())
	}
	http.Error(w, says, http.StatusUnauthorized)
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
		if err != nil {
			m.refuseCredential(w, r, value, err)
			return
		}
		method := programMethod(r.URL.Path)
		rights, err := m.directory.admits(r.Context(), c.holder)
		if errors.Is(err, errSuspended) || err == nil && (!rights.Covers(method) || !c.grant.Covers(method)) {
			if err == nil && !c.grant.Covers(method) {
				// The person was not asked about: a narrower key says nothing of them.
				w.Header().Set(attach.ReasonHeader, attach.Reason{Domain: pderr.Domain, Reason: string(pderr.MethodNotGranted)}.String())
			}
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
			var who person.Person
			if who, err = m.directory.people.Of(r.Context(), pdid.Id(c.holder)); err == nil {
				user, err = m.store.SignIn(r.Context(), hubstore.SignIn{ID: c.holder, Name: who.Name})
			}
		}
		if err != nil {
			http.Error(w, "roster unavailable", http.StatusServiceUnavailable)
			return
		}
		user.Admin = c.node == uuid.Nil && rights.Covers(adminMethod) && c.grant.Covers(adminMethod)
		user.NodeScope = c.node
		session, done := m.uses.track(r.Context(), user, c, rights, func(ctx context.Context) bool {
			again, err := m.credential(ctx, value)
			if err != nil || again.key != c.key || again.holder != c.holder || again.node != c.node || !again.grant.Covers(method) {
				return false
			}
			allowed, err := m.directory.admits(ctx, c.holder)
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
