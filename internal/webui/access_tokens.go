package webui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	pdweb "github.com/lesomnus/payday/web"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/resource"
)

// A personal access token is how somebody's own programs use a hub: what they
// may reach is what they may reach, and which routes is [accessTokenRoute]. It
// is made and revoked in the browser, never by a token.

const (
	accessTokensPath = "/hub/tokens"
	maxUserTokens    = 32
	// A token has an end, always: nobody notices one that was forgotten.
	defaultTokenDays = 90
	maxTokenDays     = 365
	maxTokenName     = 64
)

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
	// mu also orders looking a token up with revoking it: what was looked up
	// before is here to be ended after.
	mu   sync.Mutex
	open map[*tokenUse]struct{}
}

type tokenUse struct {
	token, user uuid.UUID
	cancel      context.CancelFunc
}

func (u *tokenUses) end(which func(*tokenUse) bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.endLocked(which)
}

func (u *tokenUses) endLocked(which func(*tokenUse) bool) {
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

// byAccessToken authenticates a request that shows a personal access token, and
// leaves every other to next as it came. There is no cookie and need be no
// Origin: a page of another site can make a browser send neither this header nor
// the token in it.
//
// Bearer credentials that are not of this kind are not for the hub; a proxy in
// front of it may add its own.
func (a *browserAuth) byAccessToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := attach.Bearer(r)
		if attachedRequest(r) || !strings.HasPrefix(token, hubstore.AccessTokenPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		refuseTo := func(w http.ResponseWriter, status int, message string) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.Error(w, message, status)
		}
		refuse := func(status int, message string) { refuseTo(w, status, message) }
		if !a.fromOrigin(r) {
			refuse(http.StatusForbidden, "origin refused")
			return
		}
		if !accessTokenRoute(r) {
			a.refusedToken(w, r, token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				refuseTo(w, http.StatusForbidden, "an access token is not accepted for this; use the browser")
			}))
			return
		}
		m := a.members
		if m.tokens.blocked(r) {
			w.Header().Set("Retry-After", "60")
			refuse(http.StatusTooManyRequests, "too many refused access tokens; wait a minute")
			return
		}
		session, done, err := a.useToken(r, token)
		switch {
		case errors.Is(err, hubstore.ErrNoAccessToken):
			// A client left running with a revoked token asks again and again
			// and guesses nothing. Behind a proxy it would shut out everybody.
			m.tokens.addOnce(r, token)
			refuse(http.StatusUnauthorized, "access token refused; it is wrong or was revoked")
			return
		case errors.Is(err, hubstore.ErrAccessTokenExpired):
			refuse(http.StatusUnauthorized, "access token refused; it has expired")
			return
		case errors.Is(err, errSuspended):
			refuse(http.StatusForbidden, "access token refused: "+err.Error())
			return
		case err != nil:
			unavailable(w, err)
			return
		}
		defer done()
		// It has done its part, and nothing behind this is to see it.
		r = r.Clone(context.WithValue(r.Context(), accessTokenKey{}, session))
		r.Header.Del("Authorization")
		next.ServeHTTP(w, r)
	})
}

// refusedToken refuses a request no access token is accepted for. One that would
// change a host is recorded as the browser's are, by the token's id. The answer
// is the same whatever the token is, so that it does not tell a wrong one, and a
// wrong one is nobody's and is not recorded.
func (a *browserAuth) refusedToken(w http.ResponseWriter, r *http.Request, value string, refuse http.Handler) {
	connection, asked := "", r
	if handle, rest, ok := splitConnection(r.URL.Path); ok {
		// It goes into a line of the log as it was asked.
		connection = strings.Trim(strconv.Quote(handle), `"`)
		asked = stripped(r.Clone(r.Context()), rest)
	}
	if !changesHost(asked) && (connection != "" || !startsUpdate(asked)) {
		refuse.ServeHTTP(w, r)
		return
	}
	token, user, err := a.members.store.UseAccessToken(r.Context(), value)
	if err != nil {
		if !errors.Is(err, hubstore.ErrNoAccessToken) && !errors.Is(err, hubstore.ErrAccessTokenExpired) {
			log.Printf("cxz web: a refused host change is not recorded: %v", err)
		}
		refuse.ServeHTTP(w, r)
		return
	}
	a.record(w, asked, connection, "access token "+token.ID.String()+" of user "+user.ID.String(), refuse)
}

// fromOrigin reports a request that is addressed to this gateway, and does not
// say it comes from elsewhere.
func (a *browserAuth) fromOrigin(r *http.Request) bool {
	u, _ := url.Parse(a.origin)
	origin := r.Header.Get("Origin")
	return r.Host == u.Host && (origin == "" || origin == a.origin)
}

// useToken answers what a token is good for. The request it is for ends with
// the token, be that by its time, by being revoked or by its owner's suspension.
func (a *browserAuth) useToken(r *http.Request, value string) (browserSession, func(), error) {
	uses := &a.members.uses
	uses.mu.Lock()
	token, user, err := a.members.store.UseAccessToken(r.Context(), value)
	if err != nil {
		uses.mu.Unlock()
		return browserSession{}, nil, err
	}
	ctx, cancel := context.WithDeadline(context.Background(), token.Expires)
	use := &tokenUse{token: token.ID, user: user.ID, cancel: cancel}
	if uses.open == nil {
		uses.open = map[*tokenUse]struct{}{}
	}
	uses.open[use] = struct{}{}
	uses.mu.Unlock()
	done := func() {
		cancel()
		uses.mu.Lock()
		delete(uses.open, use)
		uses.mu.Unlock()
	}
	// Looked at only now that suspending them would end this; see
	// [browserAuth.recheck].
	if a.hub.suspension(user.ID) != "" {
		done()
		return browserSession{}, nil, errSuspended
	}
	// The store has what they were when they signed in, which for a session is
	// at most hours ago and for a token may be a year.
	user.Admin = user.Admin && a.members.administers(user)
	return browserSession{ctx: ctx, cancel: cancel, user: user}, done, nil
}

type accessTokenView struct {
	ID       uuid.UUID  `json:"id"`
	Name     string     `json:"name"`
	Created  time.Time  `json:"date_created"`
	Expires  time.Time  `json:"date_expires"`
	LastUsed *time.Time `json:"date_last_used,omitempty"`
}

func viewAccessToken(v hubstore.AccessToken) accessTokenView {
	out := accessTokenView{ID: v.ID, Name: v.Name, Created: v.Created, Expires: v.Expires}
	if !v.LastUsed.IsZero() {
		out.LastUsed = &v.LastUsed
	}
	return out
}

// serveAccessTokens is how a signed-in user manages their own access tokens.
// Administrators have no say in others': suspending somebody covers theirs.
func (a *browserAuth) serveAccessTokens(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	rest := strings.TrimPrefix(r.URL.Path, accessTokensPath)
	switch {
	case rest == "" && r.Method == http.MethodGet:
		tokens, err := a.members.store.AccessTokens(r.Context(), user.ID)
		if err != nil {
			unavailable(w, err)
			return
		}
		out := []accessTokenView{}
		for _, v := range tokens {
			out = append(out, viewAccessToken(v))
		}
		writeJSON(w, map[string]any{"tokens": out})
	case rest == "" && r.Method == http.MethodPost:
		a.createAccessToken(w, r, user)
	case rest != "" && r.Method == http.MethodDelete:
		id, err := uuid.Parse(strings.TrimPrefix(rest, "/"))
		if err == nil {
			err = a.revokeAccessToken(r.Context(), user, id)
		} else {
			err = hubstore.ErrNoAccessToken
		}
		if errors.Is(err, hubstore.ErrNoAccessToken) {
			http.Error(w, "no such access token", http.StatusNotFound)
			return
		}
		if err != nil {
			unavailable(w, err)
			return
		}
		log.Printf("cxz web: user %s revoked access token %s", user.ID, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *browserAuth) createAccessToken(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	var req struct {
		Name string `json:"name"`
		Days *int   `json:"days"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil {
		http.Error(w, "an access token needs a name", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > maxTokenName || strings.ContainsFunc(name, unicode.IsControl) {
		http.Error(w, "an access token's name is 1-64 characters", http.StatusBadRequest)
		return
	}
	days := defaultTokenDays
	if req.Days != nil {
		days = *req.Days
	}
	if days < 1 || days > maxTokenDays {
		http.Error(w, "an access token is good for 1-365 days", http.StatusBadRequest)
		return
	}
	token, value, err := a.members.store.CreateAccessToken(r.Context(), user.ID, name, time.Duration(days)*24*time.Hour, maxUserTokens)
	if errors.Is(err, hubstore.ErrTooManyAccessTokens) {
		http.Error(w, "too many access tokens; revoke one first", http.StatusConflict)
		return
	}
	if err != nil {
		unavailable(w, err)
		return
	}
	log.Printf("cxz web: user %s made access token %s until %s", user.ID, token.ID, token.Expires.Format(time.RFC3339))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, struct {
		accessTokenView
		Token string `json:"token"`
	}{viewAccessToken(token), value})
}

// revokeAccessToken takes a token away and ends what is under way with it.
func (a *browserAuth) revokeAccessToken(ctx context.Context, user hubstore.User, id uuid.UUID) error {
	uses := &a.members.uses
	uses.mu.Lock()
	defer uses.mu.Unlock()
	// Not to be given up on halfway because the browser left.
	if err := a.members.store.DeleteAccessToken(context.WithoutCancel(ctx), user.ID, id); err != nil {
		return err
	}
	uses.endLocked(func(u *tokenUse) bool { return u.token == id })
	return nil
}
