package webui

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	pdweb "github.com/lesomnus/payday/web"

	"github.com/lesomnus/cxz/internal/attachmenthttp"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/cxz/resource"
)

// Identity makes the gateway a hub of several people: a session is somebody's,
// and what it reaches depends on whose it is. Without it the gateway has one
// owner, and every session is theirs.
type Identity struct {
	// StateDir holds the hub's own store. It is written to.
	StateDir string
	// TokenLogin keeps the shared access token as a way in, as the hub's one
	// built-in administrator.
	TokenLogin bool
	OIDC       *OIDC
	Roster     *Roster
}

// OIDC is the provider people sign in with.
type OIDC struct {
	Issuer, ClientID, ClientSecret string
	// RootCAs verify the provider. Nil is the system's.
	RootCAs *x509.CertPool
	Scopes  []string
}

func (v *Identity) validate() error {
	if v == nil {
		return nil
	}
	if v.StateDir == "" {
		return fmt.Errorf("identity requires state_dir")
	}
	if !v.TokenLogin && v.OIDC == nil {
		return fmt.Errorf("identity with token_login off requires oidc; nobody could sign in")
	}
	if (v.OIDC == nil) != (v.Roster == nil) {
		return fmt.Errorf("identity requires oidc and roster together")
	}
	if v.Roster != nil {
		if err := v.Roster.validate(); err != nil {
			return err
		}
	}
	if o := v.OIDC; o != nil {
		u, err := url.Parse(o.Issuer)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("identity oidc issuer must be an https URL")
		}
		if !carriesSecrets(u) {
			return fmt.Errorf("identity oidc issuer %q must use https; http is accepted only for a loopback address", o.Issuer)
		}
		if o.ClientID == "" || o.ClientSecret == "" {
			return fmt.Errorf("identity oidc requires client_id and client_secret_file")
		}
		if len(o.Scopes) > 0 && !slices.Contains(o.Scopes, "openid") {
			return fmt.Errorf("identity oidc scopes must include openid")
		}
	}
	return nil
}

// carriesSecrets reports a URL that may be sent a credential: TLS, or an
// address that never leaves this machine.
func carriesSecrets(u *url.URL) bool {
	return u.Scheme == "https" || (u.Scheme == "http" && Loopback(u.Hostname()))
}

// A person may hold as many sessions as the one owner of a gateway could, and
// everybody together this many, so nobody signs the others out of a hub.
const (
	maxUserSessions = 128
	maxHubSessions  = 4096
)

// members is what a gateway with an [Identity] knows about people.
type members struct {
	config Identity
	store  *hubstore.Store
	// archives are the skills being sent here; see [browserAuth.uploadSkill].
	archives  *skillsource.Stage
	oidc      *oidcLogin
	directory *directory
	catalog   connectioncatalog.Hub
	failures  failures
	joins     failures
	tokens    failures
	uses      tokenUses
}

// authorize decides whether a user may reach a connection this hub fronts. It
// is the only such decision: routing asks it, and so does the list, so what a
// user is offered and what they can open stay the same set.
//
// Connections written in the configuration belong to the hub, which is to say
// to its administrators. A node is its owner's and nobody else's: administering
// a hub is not a way into the machines people attach to it.
func (a *browserAuth) authorize(user hubstore.User, r *remote) bool {
	if r.Node {
		return r.owner == user.ID && r.joined.Load() && (user.NodeScope == uuid.Nil || user.NodeScope == r.ID)
	}
	return user.Admin
}

// catalogOf is the list one browser is given. Nobody but an administrator can
// use the hub's own installation, so for everybody else its row says only that
// this is where to sign in.
func (a *browserAuth) catalogOf(user hubstore.User, signedIn bool) connectioncatalog.Hub {
	all := a.members.catalog
	out := connectioncatalog.Hub{Self: all.Self, SignInOnly: !signedIn || !user.Admin}
	for _, r := range all.Remotes {
		if remote := a.hub.find(r.Name); signedIn && remote != nil && a.authorize(user, remote) {
			out.Remotes = append(out.Remotes, r)
		}
	}
	if signedIn {
		nodes := slices.DeleteFunc(a.hub.nodesOf(user.ID), func(node *remote) bool { return !a.authorize(user, node) })
		out.Remotes = append(out.Remotes, a.hub.rows(nodes)...)
	}
	return out
}

// scopeMember is [scopeConnection] for a hub with an [Identity]: a handle is
// looked for among what the asking user may reach, since two people may call
// their nodes by one name. What is not there stays on the path, whether it is
// somebody else's or nobody's, and [browserAuth.serveMembers] refuses it.
//
// Requests of a hub this gateway is attached to have no user here and are
// served by configured, as they are without an identity.
func (a *browserAuth) scopeMember(configured, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attachedRequest(r) {
			configured.ServeHTTP(w, r)
			return
		}
		handle, rest, ok := splitConnection(r.URL.Path)
		if !ok || opensBookmark(r, rest) {
			next.ServeHTTP(w, r)
			return
		}
		session, signedIn := a.sessionOf(r)
		items, err := a.catalogOf(session.user, signedIn).List(r.Context())
		if err != nil {
			http.Error(w, "invalid connection catalogue", http.StatusInternalServerError)
			return
		}
		found := connectioncatalog.Resolve(items, handle)
		if found == nil {
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		if found.GetTransport() == "gateway" {
			remote := a.hub.node(uuid.UUID(found.GetId()))
			if remote == nil {
				remote = a.hub.find(found.GetName())
			}
			if remote == nil {
				// Removed since it was listed.
				next.ServeHTTP(w, r)
				return
			}
			ctx = context.WithValue(ctx, remoteKey{}, remote)
		}
		next.ServeHTTP(w, stripped(r.Clone(ctx), rest))
	})
}

// reachesInstallation reports a path that is answered by the Manager or the
// host rather than by the browser UI's own files.
func reachesInstallation(r *http.Request) bool {
	return pdweb.Rpc(r) || slices.ContainsFunc(installationPaths, func(prefix string) bool {
		return strings.HasPrefix(r.URL.Path, prefix)
	})
}

// permits checks the Manager methods a browser request uses, after the
// connection prefix has been resolved. A WebSocket or raw upload carries
// the same operation as its RPC and needs the same grant.
func (s browserSession) permits(path string, connection bool) bool {
	switch {
	case !connection && (path == nodesPath || strings.HasPrefix(path, nodesPath+"/")):
		return s.grants.Covers(nodesMethod)
	case !connection && (path == updatesPath || strings.HasPrefix(path, updatesPath+"/")):
		return s.grants.Covers(updatesMethod)
	case strings.HasPrefix(path, "/terminal/"):
		return s.grants.Covers(resource.ProjectService_Terminal_FullMethodName)
	case path == "/login/session":
		return s.grants.Covers(resource.ProjectService_SessionLogin_FullMethodName)
	case path == "/login/auxiliary":
		return s.grants.Covers(resource.ProjectService_AuxiliaryLogin_FullMethodName)
	case path == "/editor/connect":
		// editorProxy.connect resolves the project before opening its editor.
		return s.grants.Covers(resource.ProjectService_Get_FullMethodName) && s.grants.Covers(resource.ProjectService_Editor_FullMethodName)
	case strings.HasPrefix(path, "/editor/"):
		return s.grants.Covers(resource.ProjectService_EditorTunnel_FullMethodName)
	case strings.HasPrefix(path, attachmenthttp.Prefix):
		return s.grants.Covers("/cxz.SessionService/Upload") // as in attachmenthttp.Guard
	}
	method := strings.TrimPrefix(path, "/rpc-stream")
	return !streamRPCPath.MatchString(method) || s.grants.Covers(method)
}

// serveMembers is what [browserAuth.wrap] does for a hub with an [Identity],
// once the request is known to come from this origin.
func (a *browserAuth) serveMembers(w http.ResponseWriter, r *http.Request, next http.Handler) {
	session, signedIn := a.sessionOf(r)
	scoped := a.scoped(r)
	path := r.URL.Path
	// A connection this user may reach is off the path by now. A handle that is
	// still there names one of somebody else's or none at all, and the answer
	// does not say which.
	connection := scoped != nil
	if _, rest, ok := splitConnection(path); ok && !connection {
		connection, path = true, rest
	}

	if signedIn && !session.permits(path, connection) {
		http.Error(w, "roster permission denied", http.StatusForbidden)
		return
	}
	if !connection {
		switch {
		case path == "/auth/methods" && r.Method == http.MethodGet:
			writeJSON(w, a.methods())
			return
		case path == "/auth/cli" && r.Method == http.MethodGet:
			c := a.members.config
			if c.Roster == nil || c.Roster.CLIClientID == "" {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, map[string]string{"issuer": c.OIDC.Issuer, "client_id": c.Roster.CLIClientID, "audience": c.Roster.Audience})
			return
		case path == oidcLoginPath && r.Method == http.MethodGet && a.members.oidc != nil:
			a.members.oidc.login(w, r)
			return
		case path == oidcCallbackPath && r.Method == http.MethodGet && a.members.oidc != nil:
			a.oidcCallback(w, r)
			return
		case path == "/auth/login" && r.Method == http.MethodPost:
			a.login(w, r)
			return
		case path == "/auth/logout" && r.Method == http.MethodPost:
			a.logout(w, r)
			return
		case path == connectionListPath && r.Method == http.MethodPost:
			writeCatalog(w, a.catalogOf(session.user, signedIn))
			return
		case path == nodesPath || strings.HasPrefix(path, nodesPath+"/"):
			if !signedIn {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
			a.serveNodes(w, r, session.user)
			return
		case path == updatesPath || strings.HasPrefix(path, updatesPath+"/"):
			if !signedIn {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
			a.serveUpdates(w, r, session.user)
			return
		case path == accessTokensPath || strings.HasPrefix(path, accessTokensPath+"/"):
			if !signedIn {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
			a.serveAccessTokens(w, r, session.user)
			return
		case path == skillsPath || path == skillArchivesPath || strings.HasPrefix(path, skillsPath+"/"):
			if !signedIn {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
			a.serveSkills(w, r, session.user)
			return
		case path == accountsPath || strings.HasPrefix(path, accountsPath+"/"):
			if !signedIn {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
			a.serveAccounts(w, r, session.user)
			return
		case path != "/auth/status" && !reachesInstallation(r):
			next.ServeHTTP(w, r)
			return
		}
	}

	allowed := signedIn && session.user.Admin && !connection
	if scoped != nil {
		allowed = signedIn && a.authorize(session.user, scoped)
	}
	if connection && !allowed && navigates(r, path) {
		// A bookmark opened before signing in, or into something that is not
		// this user's: the page is this gateway's own files, which are the same
		// for everybody, and says so itself.
		next.ServeHTTP(w, unscoped(r))
		return
	}
	if !signedIn {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	r, done := session.bind(r)
	defer done()
	if !connection && path == "/auth/status" {
		w.Header().Set("Payday-Identity", a.identityOf(session.user))
		writeJSON(w, struct {
			ID    string `json:"id"`
			Email string `json:"email"`
			Name  string `json:"name"`
			Admin bool   `json:"admin"`
		}{session.user.ID.String(), session.user.Email, session.user.Name, session.user.Admin})
		return
	}
	if !allowed {
		if connection {
			http.Error(w, "this connection is not yours", http.StatusForbidden)
		} else {
			http.Error(w, "only an administrator of this hub may use its installation", http.StatusForbidden)
		}
		return
	}
	if scoped != nil {
		switch {
		case path == connectionListPath && r.Method == http.MethodPost:
			writeCatalog(w, a.catalogOf(session.user, true))
			return
		case path == "/auth/login":
			http.Error(w, "a connection is signed in to by the gateway, not by the browser", http.StatusNotFound)
			return
		case path == "/auth/status":
			// The remote's session is this hub's, so the identity it reports is
			// one and the same for everybody here. The cache it partitions is
			// not: two people of one browser must not read each other's.
			scoped.signIn(w, func(identity string) string {
				return a.identityOf(session.user, scoped.key(), identity)
			})
			return
		case path == "/auth/logout" && r.Method == http.MethodPost:
			scoped.logOut(w)
			return
		}
	}
	next.ServeHTTP(w, r)
}

// navigates reports a browser opening a page of the UI, by the path it has
// behind any connection prefix.
func navigates(r *http.Request, path string) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		strings.Contains(r.Header.Get("Accept"), "text/html") && !pdweb.Rpc(r) && clientNavigation(path)
}

func (a *browserAuth) methods() signInMethods {
	if a.members == nil {
		return signInMethods{Token: true}
	}
	return signInMethods{Token: a.members.config.TokenLogin, OIDC: a.members.oidc != nil}
}

type signInMethods struct {
	Token bool `json:"token"`
	OIDC  bool `json:"oidc"`
}

// identityOf names a user's cache partition: their id, which outlives both the
// session and this process, and what within the hub it is a partition of.
func (a *browserAuth) identityOf(user hubstore.User, of ...string) string {
	if a.members == nil {
		return a.identity()
	}
	digest := sha256.Sum256([]byte("cxz.web.cache:" + strings.Join(append([]string{user.ID.String()}, of...), "\x00")))
	return hex.EncodeToString(digest[:16])
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("cxz web: %v", err)
	}
}

// failures slows guessing at a credential: an address that keeps getting
// it wrong is not listened to until the minute is over. Behind a proxy every
// browser has the proxy's address, and shares its allowance.
type failures struct {
	mu    sync.Mutex
	since time.Time
	count map[string]int
	// seen are the ones added once already; see [failures.addOnce].
	seen map[[32]byte]bool
}

const (
	failuresPerMinute = 10
	failureAddresses  = 4096
)

func (f *failures) blocked(r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Since(f.since) < time.Minute && f.count[address(r)] >= failuresPerMinute
}

func (f *failures) add(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addLocked(r)
}

// addOnce counts a credential the first time only that it is wrong: showing the
// same one again is no guess.
func (f *failures) addOnce(r *http.Request, credential string) {
	key := sha256.Sum256([]byte(address(r) + "\x00" + credential))
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Since(f.since) < time.Minute && f.seen[key] {
		return
	}
	f.addLocked(r)
	if len(f.seen) < failuresPerMinute*failureAddresses {
		f.seen[key] = true
	}
}

func (f *failures) addLocked(r *http.Request) {
	if time.Since(f.since) >= time.Minute {
		f.since, f.count, f.seen = time.Now(), map[string]int{}, map[[32]byte]bool{}
	}
	key := address(r)
	if _, known := f.count[key]; known || len(f.count) < failureAddresses {
		f.count[key]++
	}
}

func address(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
