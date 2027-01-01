package webui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	pdweb "github.com/lesomnus/payday/web"
	"github.com/lesomnus/roster/reach"
	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/cxz/resource"
)

const cookieName = "__Host-cxz"
const lifetime = 12 * time.Hour

type Config struct {
	Listen, Origin, Certificate, Key, Token string
	ConnectionAlias                         string
	ConnectionID                            uuid.UUID
	// TLSProxy is a gateway behind a proxy that ends TLS for its https
	// origin -- an Ingress with the organisation's certificate. It listens in
	// plaintext and tells the browser what the proxy's TLS lets it: HSTS and
	// Secure cookies, as for its own certificate.
	TLSProxy bool
	// Connections are other gateways this one fronts. The browser reaches them
	// at this origin under the connection prefix, and their sessions are held
	// here rather than handed to it.
	Connections         []connectioncatalog.Remote
	ConfigurationEditor http.Handler
	// Host answers for the settings of the installation's host, nil when there is
	// none to ask. HostChanges lets a browser change them; see hostRoute.
	Host        http.Handler
	HostChanges bool
	// Audit keeps the changes of a host that went through this gateway.
	Audit *hostaudit.Log
	// Attach is a hub this gateway dials out to and then serves, for when
	// nothing can dial this gateway. A request arriving that way is the hub's,
	// which authenticated the person; see attachedRequest.
	Attach *attach.Target
	// Identity makes this a hub of several people; see [Identity].
	Identity *Identity
}

// Loopback reports a host the browser can only reach on this machine. It is the
// one place plaintext is allowed: Chrome and Firefox already treat
// http://127.0.0.1 as a secure context, so the UI keeps every API that needs
// one, and the bytes TLS would protect never reach a network. A name resolving
// elsewhere is not this, so only the literals are accepted.
func Loopback(host string) bool { return attach.Loopback(host) }

func (c Config) Validate() error {
	if c.ConnectionAlias != "" && !connectioncatalog.Addressable(c.ConnectionAlias) {
		return fmt.Errorf("connection alias must be 1–40 lowercase letters, digits or hyphens and start with a letter or digit")
	}
	u, err := url.Parse(c.Origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("origin must be https://host[:port], or http://127.0.0.1[:port], without a path")
	}
	if c.Listen == "" {
		return fmt.Errorf("listen is required")
	}
	// Whether the listener is reachable from a network is not visible here: the
	// installed gateway binds every interface inside its own namespace and is
	// published to one host address. Each caller gates the address it owns.
	if c.TLSProxy {
		if u.Scheme != "https" {
			return fmt.Errorf("a gateway behind a TLS proxy serves an https origin, not %q", c.Origin)
		}
		if c.Certificate != "" || c.Key != "" {
			return fmt.Errorf("behind a TLS proxy the proxy holds the certificate; drop tls-cert and tls-key")
		}
	} else if u.Scheme == "http" {
		if !Loopback(u.Hostname()) {
			return fmt.Errorf("origin %q must use https; http is accepted only for a loopback address", c.Origin)
		}
		if c.Certificate != "" || c.Key != "" {
			return fmt.Errorf("an http origin serves no certificate; use an https origin or drop tls-cert and tls-key")
		}
	} else if c.Certificate == "" || c.Key == "" {
		return fmt.Errorf("an https origin requires tls-cert and tls-key")
	}
	if len(c.Token) < 32 {
		return fmt.Errorf("web access token must contain at least 32 bytes")
	}
	if a := c.Attach; a != nil {
		if err := attach.ValidateOrigin(a.Origin); err != nil {
			return err
		}
		if len(a.Token) < 32 {
			return fmt.Errorf("hub attach token must contain at least 32 bytes")
		}
	}
	return c.Identity.validate()
}

func (c Config) plaintext() bool { return c.Certificate == "" && c.Key == "" }

type browserSession struct {
	ctx    context.Context
	cancel context.CancelFunc
	// user is whose it is, in a hub with an [Identity]. Otherwise it is zero
	// and every session is the owner's.
	user   hubstore.User
	grants reach.Reach
}

// bind ends a request with the session it is made under: signing out or expiry
// cancels a stream already open.
func (s browserSession) bind(r *http.Request) (*http.Request, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.ctx, cancel)
	return r.WithContext(ctx), func() {
		stop()
		cancel()
	}
}

type browserAuth struct {
	origin  string
	catalog func(http.ResponseWriter)
	// transport is whether TLS carries this origin. HSTS is a promise about a
	// host, and a loopback gateway must not make it: it is ignored over
	// plaintext today, and would outlive this installation if it were not.
	transport bool
	token     [32]byte
	mu        sync.Mutex
	sessions  map[[32]byte]browserSession
	// hub is the connections this gateway fronts, nil when it serves only
	// itself.
	hub *hub
	// audit is where changes of a host are recorded, nil for the log only.
	audit *hostaudit.Log
	// members is who may sign in and what each reaches, nil when the gateway
	// has one owner.
	members *members
}

// scoped is the connection a request was scoped to, when it is one this
// gateway fronts.
func (a *browserAuth) scoped(r *http.Request) *remote {
	if found, ok := r.Context().Value(remoteKey{}).(*remote); ok {
		return found
	}
	return a.hub.find(scopedConnection(r))
}

// signedIn reports a live session with this gateway. A connection behind it is
// reached with a session this gateway holds, so the browser has to have proven
// itself here first -- otherwise reaching this origin would be reaching every
// installation it fronts.
func (a *browserAuth) signedIn(r *http.Request) bool {
	if attachedRequest(r) {
		return true
	}
	_, ok := a.sessionOf(r)
	return ok
}

// sessionOf is the live session a request carries, or what its access token is
// good for.
func (a *browserAuth) sessionOf(r *http.Request) (browserSession, bool) {
	if s, ok := tokenSession(r); ok {
		return s, true
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return browserSession{}, false
	}
	s, ok := a.session(c.Value)
	if !ok || a.members == nil || s.user.ID == hubstore.LocalOwner {
		return s, ok
	}
	// Also check on use. The directory bounds repeated calls by its cache
	// lifetime, including when a watch is interrupted.
	rights, err := a.members.permissions(r.Context(), s.user.ID, s.user.Issued)
	if err != nil || !slices.Equal(s.grants.Everywhere, rights.Everywhere) {
		if r.Context().Err() == nil {
			a.mu.Lock()
			key := sha256.Sum256([]byte(c.Value))
			if _, present := a.sessions[key]; present {
				a.revoke(key)
			}
			a.mu.Unlock()
		}
		return browserSession{}, false
	}
	return s, s.ctx.Err() == nil
}

// Handler authenticates browser requests; the Manager handles Connect RPCs.
// The returned close function stops gateway streams, never the Manager/agents.
func Handler(c Config, conn grpc.ClientConnInterface, assets fs.FS, rpc http.Handler) (http.Handler, func(), error) {
	if err := c.Validate(); err != nil {
		return nil, nil, err
	}
	if rpc == nil {
		return nil, nil, fmt.Errorf("Manager Connect handler is required")
	}
	editorProxy := &editorProxy{client: resource.NewProjectServiceClient(conn), connected: make(map[string]editorConnection)}
	mux := http.NewServeMux()
	mux.Handle("/", spaFiles(assets))
	mux.Handle("/editor/", answeringWhileSent(editorProxy))
	mux.Handle("/terminal/", &terminalProxy{client: resource.NewProjectServiceClient(conn)})
	mux.Handle("/login/", &loginProxy{client: resource.NewProjectServiceClient(conn)})
	mux.Handle("/attachments/", &attachmentRoute{raw: rpc})
	mux.Handle("/rpc-stream/", &rpcStreamProxy{rpc: rpc})
	configuration := c.ConfigurationEditor
	if configuration == nil {
		configuration = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Start cxz web config-editor on the installation host.", http.StatusServiceUnavailable)
		})
	}
	mux.Handle(configeditor.Prefix, answeringWhileSent(configuration))
	auth := &browserAuth{audit: c.Audit, origin: c.Origin, catalog: c.listConnection, transport: !c.plaintext() || c.TLSProxy, token: sha256.Sum256([]byte(c.Token)), sessions: make(map[[32]byte]browserSession)}
	mux.Handle(hostadmin.Prefix, &hostRoute{host: c.Host, changes: c.HostChanges})
	fronted, err := newHub(c.Connections, func(r connectioncatalog.Remote) string {
		return connectionPrefix + r.Name
	})
	if err != nil {
		return nil, nil, err
	}
	auth.hub = fronted
	if v := c.Identity; v != nil {
		auth.members = &members{config: *v, catalog: c.catalog()}
		if v.OIDC != nil {
			if auth.members.oidc, err = newOIDCLogin(*v.OIDC, c.Origin); err != nil {
				return nil, nil, err
			}
		}
		if auth.members.store, err = hubstore.Open(context.Background(), v.StateDir); err != nil {
			return nil, nil, err
		}
		if auth.members.archives, err = skillsource.NewStage(filepath.Join(v.StateDir, "skill-uploads")); err != nil {
			_ = auth.members.store.Close()
			return nil, nil, err
		}
		if v.Roster != nil {
			auth.members.directory, err = openDirectory(*v.Roster, v.OIDC.Issuer, auth.members.oidc.client)
			if err != nil {
				_ = auth.members.store.Close()
				return nil, nil, fmt.Errorf("identity roster: %w", err)
			}
		}
		if err = fronted.load(context.Background(), auth.members.store); err == nil {
			err = auth.recheck(context.Background())
		}
		if err == nil {
			fronted.updates, err = newUpdates(context.Background(), auth)
		}
		if err != nil {
			if auth.members.directory != nil {
				auth.members.directory.conn.Close()
			}
			_ = auth.members.store.Close()
			return nil, nil, err
		}
		fronted.store = auth.members.store
		fronted.mirror = newMirror(auth.members.store)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A path scoped to a connection this gateway fronts is that gateway's
		// to answer. Nothing here looks at the body to decide: the connection
		// arrived in the path, which is what lets a call this build does not
		// know still reach an installation that does.
		if scoped := auth.scoped(r); scoped != nil {
			auth.audited(w, r, scoped.key(), scoped)
			return
		}
		if pdweb.Rpc(r) {
			rpc.ServeHTTP(w, r)
			return
		}
		auth.audited(w, r, "", mux)
	})
	wrapped := auth.wrap(refuseHostOnly(handler))
	served := scopeConnection(c.catalog(), wrapped)
	if auth.members != nil {
		served = auth.byAccessToken(auth.scopeMember(served, wrapped))
	}
	fromHub := newNodeUpdates(c, conn)
	// A remote attaching is not a browser and has no session here: the
	// credential it presents is checked before anything else is read.
	entry := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == hubupdate.Path {
			fromHub.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == attach.Path && fronted.attachable() {
			fronted.accept(w, r)
			return
		}
		if r.URL.Path == attach.JoinPath {
			if auth.members == nil {
				http.Error(w, "this gateway takes no nodes", http.StatusNotFound)
				return
			}
			auth.join(w, r)
			return
		}
		served.ServeHTTP(w, r)
	})
	stopDirectory := func() {}
	if auth.members != nil {
		stopDirectory = auth.startDirectory()
	}
	return entry, func() {
		stopDirectory()
		fronted.close()
		auth.mu.Lock()
		for k := range auth.sessions {
			auth.revoke(k)
		}
		auth.mu.Unlock()
		if auth.members != nil {
			auth.members.uses.end(func(*tokenUse) bool { return true })
			_ = auth.members.store.Close()
		}
	}, nil
}

// installationPaths are answered by the Manager or the host, and so need a
// session. What the mux serves besides is the browser UI's own files.
var installationPaths = []string{"/cxz.", "/editor/", "/terminal/", "/login/", "/attachments/", "/rpc-stream/", configeditor.Prefix, hostadmin.Prefix}

type attachedKey struct{}

// attachedRequest reports a request that arrived over the connection this
// gateway opened to its hub. It is the hub's: the hub authenticated the person
// and holds no credential for this gateway -- the connection is one this side
// dialed, to a hub it verified, which is the same argument by which a mutual
// TLS handshake needs no second credential. Only Serve sets it, and only on
// that connection, so nothing a client sends can.
func attachedRequest(r *http.Request) bool {
	v, _ := r.Context().Value(attachedKey{}).(bool)
	return v
}

// originChecked reports a WebSocket upgrade whose origin was compared with the
// one it has to come from. browserAuth refuses a wrong Origin but lets a GET
// without any through, so here there has to be one. A request from the hub has
// none, since the browser's is the hub's origin and not this gateway's: the hub
// compared it, and forwards no upgrade that lacks it (see remote.ServeHTTP).
func originChecked(r *http.Request) bool {
	return attachedRequest(r) || r.Header.Get("Origin") != ""
}

func (a *browserAuth) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !strings.HasPrefix(r.URL.Path, "/editor/") {
			// Nox bundles its local typefaces as WOFF2 data URLs.
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; style-src-elem 'self' 'unsafe-inline' https://fonts.googleapis.com; style-src-attr 'unsafe-inline'; font-src 'self' data: https://fonts.gstatic.com; img-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; frame-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		}
		if a.transport {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		bodyLimit := int64(8 << 20)
		if strings.HasPrefix(r.URL.Path, "/attachments/") {
			bodyLimit = 1 << 30 // Same bound as Session.Upload; RPC JSON stays bounded.
		}
		if r.URL.Path == resource.SessionService_Import_FullMethodName {
			// One request of many messages, each of which the Manager bounds.
			bodyLimit = sessionarchive.MaxSize
		}
		if r.URL.Path == resource.SkillService_Upload_FullMethodName || r.URL.Path == skillArchivesPath {
			// The archive goes to disk as it comes, by its size and no longer. What
			// is over that is room for the pieces' headers.
			bodyLimit = skillconfig.MaxUpload + 1<<20
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		// Exact host and origin binding also protects authenticated Connect GETs.
		// A request from the hub has none to bind: the browser's origin is the
		// hub's, and the hub checked it.
		attached := attachedRequest(r)
		if !attached && !a.fromOrigin(r) {
			http.Error(w, "origin refused", http.StatusForbidden)
			return
		}
		// Nor has a program that shows an access token; see byAccessToken.
		_, program := tokenSession(r)
		if !attached && !program && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != a.origin {
			http.Error(w, "origin required", http.StatusForbidden)
			return
		}
		if a.members != nil && !attached {
			a.serveMembers(w, r, next)
			return
		}
		// Asking through any connection gives the same list, so the catalogue is
		// answered here whichever connection the path was scoped to.
		if a.catalog != nil && r.Method == http.MethodPost && r.URL.Path == connectionListPath {
			a.catalog(w)
			return
		}
		// The three sign-in paths belong to the connection the request was
		// scoped to. For one this gateway fronts they are about the session
		// held here for it, not about the browser's session with this gateway,
		// and the browser never signs in to a remote itself -- this gateway
		// does, with a token that stays on this side.
		if scoped := a.scoped(r); scoped != nil {
			switch {
			case r.URL.Path == "/auth/login":
				http.Error(w, "a connection is signed in to by the gateway, not by the browser", http.StatusNotFound)
				return
			case r.URL.Path == "/auth/status" && a.signedIn(r):
				scoped.signIn(w, nil)
				return
			case r.URL.Path == "/auth/logout" && r.Method == http.MethodPost:
				if a.signedIn(r) {
					scoped.logOut(w)
					return
				}
			}
		}
		// The hub is signed in for as long as it is attached, and signing in or
		// out is its business with the person, not this gateway's.
		if attached {
			switch r.URL.Path {
			case "/auth/status", "/auth/login":
				w.Header().Set("Payday-Identity", a.identity())
				w.WriteHeader(http.StatusNoContent)
				return
			case "/auth/logout":
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/auth/login" && r.Method == http.MethodPost {
			a.login(w, r)
			return
		}
		if r.URL.Path == "/auth/logout" && r.Method == http.MethodPost {
			a.logout(w, r)
			return
		}
		if r.URL.Path == "/auth/methods" && r.Method == http.MethodGet && a.scoped(r) == nil {
			writeJSON(w, a.methods())
			return
		}
		if reachesInstallation(r) || r.URL.Path == "/auth/status" {
			session, ok := a.sessionOf(r)
			if !ok {
				http.Error(w, "sign in required", http.StatusUnauthorized)
				return
			}
			var done func()
			r, done = session.bind(r)
			defer done()
			if r.URL.Path == "/auth/status" {
				w.Header().Set("Payday-Identity", a.identity())
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// revoke is called with the session mutex held and cancels active streams too.
func (a *browserAuth) revoke(key [32]byte) {
	if s, ok := a.sessions[key]; ok {
		s.cancel()
		delete(a.sessions, key)
	}
}
func (a *browserAuth) session(value string) (browserSession, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := sha256.Sum256([]byte(value))
	s, ok := a.sessions[key]
	if !ok {
		return browserSession{}, false
	}
	if s.ctx.Err() != nil {
		a.revoke(key)
		return browserSession{}, false
	}
	return s, true
}
func (a *browserAuth) logout(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if c, e := r.Cookie(cookieName); e == nil {
		a.revoke(sha256.Sum256([]byte(c.Value)))
	}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (a *browserAuth) login(w http.ResponseWriter, r *http.Request) {
	if m := a.members; m != nil {
		if !m.config.TokenLogin {
			http.Error(w, "token sign-in is disabled on this hub", http.StatusForbidden)
			return
		}
		if m.failures.blocked(r) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many failed sign-ins; wait a minute", http.StatusTooManyRequests)
			return
		}
	}
	var req struct {
		Token string `json:"token"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "invalid login", 400)
		return
	}
	digest := sha256.Sum256([]byte(req.Token))
	if subtle.ConstantTimeCompare(digest[:], a.token[:]) != 1 {
		if a.members != nil {
			a.members.failures.add(r)
		}
		http.Error(w, "invalid token", 401)
		return
	}
	var user hubstore.User
	var refused *refusal
	if a.members != nil {
		user, refused = a.signIn(w, r, hubstore.SignIn{ID: hubstore.LocalOwner, Name: "Administrator", Issued: time.Now()})
	} else {
		refused = a.mint(w, r, user, reach.Reach{})
	}
	if refused != nil {
		http.Error(w, refused.message, refused.status)
		return
	}
	w.Header().Set("Payday-Identity", a.identityOf(user))
	w.WriteHeader(http.StatusNoContent)
}

// full reports whether the session table has no room for another of this user's.
// It is called with the session mutex held.
func (a *browserAuth) full(user hubstore.User) bool {
	if a.members == nil {
		return len(a.sessions) >= maxUserSessions
	}
	held := 0
	for _, s := range a.sessions {
		if s.user.ID == user.ID {
			held++
		}
	}
	return held >= maxUserSessions || len(a.sessions) >= maxHubSessions
}

// mint gives the browser a new session in place of the one it had. When there
// is none to give, it says why.
func (a *browserAuth) mint(w http.ResponseWriter, r *http.Request, user hubstore.User, grants reach.Reach) *refusal {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return &refusal{http.StatusInternalServerError, "session unavailable", err}
	}
	value := hex.EncodeToString(raw[:])
	a.mu.Lock()
	now := time.Now()
	for k, t := range a.sessions {
		if t.ctx.Err() != nil {
			a.revoke(k)
		}
	}
	if a.full(user) {
		a.mu.Unlock()
		return &refusal{status: http.StatusTooManyRequests, message: "too many browser sessions; sign out or wait for expiry"}
	}
	if c, e := r.Cookie(cookieName); e == nil {
		a.revoke(sha256.Sum256([]byte(c.Value)))
	}
	sessionCtx, cancel := context.WithDeadline(context.Background(), now.Add(lifetime))
	a.sessions[sha256.Sum256([]byte(value))] = browserSession{ctx: sessionCtx, cancel: cancel, user: user, grants: grants}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(lifetime.Seconds())})
	return nil
}

// Browser cookies name renewable sessions. The cache instead names their
// authority: this installation's whole-access credential, never the cookie.
func (a *browserAuth) identity() string {
	digest := sha256.Sum256(append([]byte("cxz.web.cache:"), a.token[:]...))
	return hex.EncodeToString(digest[:16])
}

func Serve(ctx context.Context, c Config, conn grpc.ClientConnInterface, assets fs.FS, rpc http.Handler) error {
	return serve(ctx, c, conn, assets, rpc, func() (net.Listener, error) { return net.Listen("tcp", c.Listen) })
}

// serve is Serve on the listener listen opens, once the handler is ready.
func serve(ctx context.Context, c Config, conn grpc.ClientConnInterface, assets fs.FS, rpc http.Handler, listen func() (net.Listener, error)) error {
	h, closeHandler, err := Handler(c, conn, assets, rpc)
	if err != nil {
		return err
	}
	defer closeHandler()
	if c.Attach != nil {
		hub := c.Attach.Origin.Redacted()
		listener := newAttachment(hub, os.Getenv(AttachStateEnv))
		if conn != nil {
			listener.removed = func() bool { return releaseSkills(ctx, resource.NewSkillServiceClient(conn)) }
		}
		listener.Listener = attach.Listen(*c.Attach, listener.failed)
		defer listener.Close()
		served := attach.Server(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), attachedKey{}, true)))
		}))
		defer served.Close()
		recording, stopped := context.WithCancel(ctx)
		defer stopped()
		go newNodeUpdates(c, conn).run(recording)
		go func() {
			if err := served.Serve(listener); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("cxz web: attach to %s stopped: %v", hub, err)
			}
		}()
	}
	l, err := listen()
	if err != nil {
		return err
	}
	defer l.Close()
	s := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-done:
		}
	}()
	if c.plaintext() {
		err = s.Serve(l)
	} else {
		err = s.ServeTLS(l, c.Certificate, c.Key)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
