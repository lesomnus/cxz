package webui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hubstore"
)

// connectionStateHeader says, on an answer this gateway makes itself because it
// could not reach a connection's gateway, which of two situations that is. The
// browser cannot read it out of a status: a 502 or 503 may equally be the
// remote's own answer. A response the remote gave never carries it.
const connectionStateHeader = "Cxz-Connection-State"

const (
	// connectionDetached is an attached connection whose gateway is not dialed
	// in. That gateway dials again by itself, so asking again later is enough.
	connectionDetached = "detached"
	// connectionUnreachable is a gateway that was asked and did not answer.
	connectionUnreachable = "unreachable"
)

// detachedRetryAfter is the Retry-After, in seconds, for a detached
// connection. A gateway that lost its hub dials again at once and
// then backs off from about a second.
const detachedRetryAfter = "2"

// hub fronts other gateways. The browser talks to this origin only, and each
// remote installation's session -- its gateway's HttpOnly cookie -- is kept
// here, server-side. It has to be: both gateways name their cookie
// `__Host-cxz`, and a `__Host-` cookie must have Path=/, so two of them cannot
// be told apart inside one browser origin.
//
// The access token of a remote never enters a browser response. Only the
// gateway's own session cookie goes upstream, and the upstream's `Set-Cookie`
// is taken here instead of being passed on.
type hub struct {
	// remotes are the connections of the configuration, by name. They are what
	// they were at startup.
	remotes map[string]*remote
	// nodes are the ones people registered, by id. They come and go.
	mu    sync.RWMutex
	nodes map[uuid.UUID]*remote
	// suspended are the users who are not admitted any more, and why.
	suspended map[uuid.UUID]string
	// changing orders what is done to the nodes and to people in the store with
	// the same done here, so that the two say the same.
	changing sync.Mutex
	// store says whose an attach credential is, nil without an [Identity].
	store *hubstore.Store
	// mirror brings what people keep here to their nodes, nil without an
	// [Identity].
	mirror *mirror
	// updates has nodes update themselves, nil without an [Identity].
	updates *updates
}

type remote struct {
	connectioncatalog.Remote
	target *url.URL
	proxy  *httputil.ReverseProxy
	client *http.Client
	// slot is the connection an attached remote opened, nil for one this
	// gateway dials. It is the proxy's and the client's Transport, so nothing
	// else here differs between the two.
	slot *attach.Slot

	// called is what a node was renamed to since it was loaded; see [remote.Name].
	called atomic.Pointer[string]
	// owner is whose node this is, and joined whether it has ever joined; a
	// connection of the configuration has neither. attaching orders attaching
	// with taking the credential away.
	owner     uuid.UUID
	created   time.Time
	joined    atomic.Bool
	attaching sync.Mutex

	mu     sync.Mutex
	cookie string
}

// Name is what this connection is called now. It takes the place of the field of
// [connectioncatalog.Remote], which says what it was called when it was made: an
// owner may rename a node while requests, its attachment and its worker
// use it, and all of those keep this same remote.
func (r *remote) Name() string {
	if name := r.called.Load(); name != nil {
		return *name
	}
	return r.Remote.Name
}

// key tells one remote from every other of this hub, whoever's they are.
func (r *remote) key() string {
	if r.Node {
		return r.ID.String()
	}
	return r.Name()
}

func newHub(remotes []connectioncatalog.Remote, prefix func(connectioncatalog.Remote) string) (*hub, error) {
	h := &hub{remotes: map[string]*remote{}, nodes: map[uuid.UUID]*remote{}}
	for _, r := range remotes {
		if r.Name == "" {
			continue
		}
		if _, exists := h.remotes[r.Name]; exists {
			continue
		}
		entry, err := newRemote(r, prefix(r))
		if err != nil {
			return nil, err
		}
		h.remotes[r.Name] = entry
	}
	return h, nil
}

// newRemote prepares one connection. prefix is the path it is reached under.
func newRemote(r connectioncatalog.Remote, prefix string) (*remote, error) {
	entry := &remote{Remote: r, client: hubClient()}
	if r.Attach {
		if r.Origin != "" {
			return nil, fmt.Errorf("connection %s: an attached connection dials in and has no origin", r.Name)
		}
		// The remote serves this connection as trusted, whatever it is
		// called; this only has to be a valid authority, and for a node one
		// that a new name does not change.
		entry.target = &url.URL{Scheme: "http", Host: entry.key()}
		entry.slot = &attach.Slot{}
		entry.client.Transport = entry.slot
	} else {
		target, err := url.Parse(r.Origin)
		if err != nil || target.Scheme == "" || target.Host == "" || target.Path != "" {
			return nil, fmt.Errorf("connection %s: origin must be scheme://host[:port] without a path", r.Name)
		}
		entry.target = target
	}
	target := entry.target
	entry.proxy = &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = target.Scheme
			p.Out.URL.Host = target.Host
			p.Out.Host = target.Host
			// The remote checks the exact origin it serves, and this is a
			// request it is answering, not one the browser made to it. An
			// attached remote checks no origin, not even that there is one:
			// the connection is the credential.
			if r.Attach {
				p.Out.Header.Del("Origin")
			} else {
				p.Out.Header.Set("Origin", r.Origin)
			}
			// The browser's cookie is this gateway's, and means nothing
			// upstream. The remote's own session is what goes.
			p.Out.Header.Del("Cookie")
			p.Out.Header.Del("Authorization")
			if cookie := entry.session(); cookie != "" {
				p.Out.Header.Set("Cookie", cookie)
			}
		},
		ModifyResponse: func(res *http.Response) error {
			if set := res.Header.Values("Set-Cookie"); len(set) > 0 {
				entry.take(set)
				res.Header.Del("Set-Cookie")
			}
			// Whether a connection was reached is this gateway's to say. A
			// remote that is itself a hub says it of its own connections.
			res.Header.Del(connectionStateHeader)
			// A redirect upstream points at a path without the connection
			// prefix, and following it would leave the connection.
			if location := res.Header.Get("Location"); strings.HasPrefix(location, "/") {
				res.Header.Set("Location", prefix+location)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return
			}
			entry.unreachable(w, err)
		},
		// A call may be a long-lived stream and a body may be a large file.
		FlushInterval: -1,
	}
	if entry.slot != nil {
		entry.proxy.Transport = entry.slot
	}
	return entry, nil
}

func (h *hub) find(name string) *remote {
	if h == nil {
		return nil
	}
	return h.remotes[name]
}

// attachable reports whether any connection dials in, which is when this
// gateway answers at attach.Path at all.
func (h *hub) attachable() bool {
	if h == nil {
		return false
	}
	if h.store != nil {
		return true
	}
	for _, r := range h.remotes {
		if r.slot != nil {
			return true
		}
	}
	return false
}

// accept takes an attaching remote's connection. The credential it presents
// is what says which connection it is: each attached connection has its own,
// so there is no name to trust from the remote.
func (h *hub) accept(w http.ResponseWriter, r *http.Request) {
	presented := attach.Bearer(r)
	var found *remote
	for _, entry := range h.remotes {
		if entry.slot == nil {
			continue
		}
		raw, err := os.ReadFile(entry.TokenFile)
		if err != nil {
			continue
		}
		// Every candidate is compared, so the time taken does not say which
		// connection a guess came close to.
		if want := strings.TrimSpace(string(raw)); len(want) >= 32 && attach.Equal(presented, want) {
			found = entry
		}
	}
	// Looked up whether or not one was found above, for the same reason.
	if h.store != nil {
		node, err := h.store.NodeByCredential(r.Context(), presented)
		if err != nil && !errors.Is(err, hubstore.ErrNoNode) {
			log.Printf("cxz web: %v", err)
		}
		if err == nil && found == nil {
			found = h.node(node.ID)
		}
	}
	if found == nil {
		http.Error(w, attach.UnknownCredential, http.StatusUnauthorized)
		return
	}
	if why := h.suspension(found.owner); found.Node && why != "" {
		refuseSuspended(w, r, found.ID, "attach", why)
		return
	}
	conn, err := attach.Accept(w, r)
	if err != nil {
		return
	}
	if found.Node {
		err = h.attachNode(r.Context(), found, presented, conn)
	} else {
		err = found.slot.Attach(conn)
	}
	if err != nil {
		log.Printf("cxz web: connection %s: attach: %v", found.key(), err)
		return
	}
	log.Printf("cxz web: connection %s attached from %s", found.key(), r.RemoteAddr)
}

func (h *hub) close() {
	if h == nil {
		return
	}
	if h.mirror != nil {
		h.mirror.close()
	}
	if h.updates != nil {
		h.updates.close()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, all := range []iter.Seq[*remote]{maps.Values(h.remotes), maps.Values(h.nodes)} {
		for r := range all {
			if r.slot != nil {
				r.slot.Close()
			}
		}
	}
}

// ServeHTTP answers a request scoped to this connection.
func (r *remote) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// The remote gets this gateway's word for the origin, not the browser's
	// header, so what it would refuse a WebSocket for is refused here.
	if req.Header.Get("Upgrade") != "" && !originChecked(req) {
		http.Error(w, "origin required", http.StatusForbidden)
		return
	}
	if r.detached() {
		r.unreachable(w, attach.ErrNotAttached)
		return
	}
	answerWhileSent(w, req)
	r.proxy.ServeHTTP(w, req)
}

// drainedBody is how much of a request nobody read net/http reads by itself to
// keep an HTTP/1.1 connection in use. With more left it closes the connection.
const drainedBody = 256 << 10

// answerWhileSent lets a request be proxied whose answer starts before all of
// it was sent on, as when a remote answers without reading it. An HTTP/1.1
// server otherwise closes the request's body once the answer starts, and a
// Transport still sending that body takes the whole call for failed and drops
// the answer it was already giving.
func answerWhileSent(w http.ResponseWriter, r *http.Request) {
	// HTTP/2 always works this way, and there a Connection header would end
	// more than this request.
	if r.ProtoMajor != 1 || http.NewResponseController(w).EnableFullDuplex() != nil {
		return
	}
	// The server does not say any more that it is going to close a connection
	// for what is left of the body, and the client would send its next request
	// on it.
	if r.ContentLength < 0 || r.ContentLength > drainedBody {
		w.Header().Set("Connection", "close")
	}
}

// answeringWhileSent is answerWhileSent for a handler that proxies all it gets.
func answeringWhileSent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answerWhileSent(w, r)
		next.ServeHTTP(w, r)
	})
}

// detached reports a connection that cannot be reached until its gateway dials
// in. There is nothing to send a request over, so none is attempted.
func (r *remote) detached() bool { return r.slot != nil && !r.slot.Attached() }

// unreachable says why a remote did not answer. Not being attached is a state
// the connection is in, not a failure of this gateway, and it is said so.
func (r *remote) unreachable(w http.ResponseWriter, err error) {
	if errors.Is(err, attach.ErrNotAttached) {
		w.Header().Set(connectionStateHeader, connectionDetached)
		w.Header().Set("Retry-After", detachedRetryAfter)
		http.Error(w, "cxz connection "+r.Name()+" is not attached", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set(connectionStateHeader, connectionUnreachable)
	http.Error(w, "cxz connection "+r.Name()+" is unreachable", http.StatusBadGateway)
}

func (r *remote) session() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cookie
}

// take keeps the session a gateway just issued. Only the one cookie this
// protocol uses is kept; anything else a gateway sets is not ours to replay.
func (r *remote) take(values []string) {
	for _, value := range values {
		name, rest, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(name) != cookieName {
			continue
		}
		v, _, _ := strings.Cut(rest, ";")
		r.mu.Lock()
		r.cookie = cookieName + "=" + v
		r.mu.Unlock()
	}
}

func (r *remote) forget() {
	r.mu.Lock()
	r.cookie = ""
	r.mu.Unlock()
}

// signIn answers whether this gateway holds a session for the remote, and gets
// one when it does not. It is the remote's `/auth/status` as seen from here:
// the browser asks about a connection, not about a credential, and the token
// stays on this side. partition, when there is one, turns the remote's identity
// into the asking user's own partition of it.
func (r *remote) signIn(w http.ResponseWriter, partition func(string) string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.detached() {
		r.unreachable(w, attach.ErrNotAttached)
		return
	}
	status, header, err := r.ask(http.MethodGet, "/auth/status", nil, r.session())
	if err != nil {
		r.unreachable(w, err)
		return
	}
	if status != http.StatusUnauthorized {
		r.identify(w, header, nil, partition)
		w.WriteHeader(status)
		return
	}
	if r.slot != nil {
		// An attached remote serves this gateway as signed in. Refusing it
		// means it does not take this connection as its hub, and the token
		// here is an attach credential, not one to sign in with.
		http.Error(w, "cxz connection "+r.Name()+" refused this gateway", http.StatusBadGateway)
		return
	}
	r.forget()
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		http.Error(w, "cxz connection "+r.Name()+" has no readable access token", http.StatusBadGateway)
		return
	}
	trimmed := strings.TrimSpace(string(token))
	body, err := json.Marshal(struct {
		Token string `json:"token"`
	}{trimmed})
	if err != nil {
		http.Error(w, "cxz connection "+r.Name()+" sign-in failed", http.StatusBadGateway)
		return
	}
	code, header, err := r.ask(http.MethodPost, "/auth/login", body, "")
	if err != nil {
		r.unreachable(w, err)
		return
	}
	if code >= 400 {
		// Not the browser's refusal to pass on. 401 here would tell it to
		// authenticate itself to a connection it never signs in to, and it
		// would offer a token box that cannot work. What failed is this
		// gateway's own sign-in, with its own configured credential.
		http.Error(w, "cxz could not sign in to connection "+r.Name()+"; check its gateway and access token", http.StatusBadGateway)
		return
	}
	r.identify(w, header, []byte(trimmed), partition)
	w.WriteHeader(code)
}

// identify passes on the connection's identity, which partitions the browser's
// read caches: two connections' records must not land in one cache. A gateway
// that reports none leaves it to be derived from the credential this one holds,
// so the partition still exists and still differs per connection.
func (r *remote) identify(w http.ResponseWriter, header http.Header, token []byte, partition func(string) string) {
	identity := header.Get("Payday-Identity")
	if identity == "" {
		identity = r.derivedIdentity(token)
	}
	if partition != nil {
		identity = partition(identity)
	}
	if identity != "" {
		w.Header().Set("Payday-Identity", identity)
	}
}

func (r *remote) derivedIdentity(token []byte) string {
	if token == nil {
		raw, err := os.ReadFile(r.TokenFile)
		if err != nil {
			return ""
		}
		token = []byte(strings.TrimSpace(string(raw)))
	}
	secret := sha256.Sum256(token)
	derived := sha256.Sum256(append([]byte("cxz.web.cache:"), secret[:]...))
	return hex.EncodeToString(derived[:16])
}

// logOut drops this gateway's session for the remote and tells the remote. The
// browser's own session with this gateway is untouched: signing out of one
// connection is not signing out of the hub.
func (r *remote) logOut(w http.ResponseWriter) {
	cookie := r.session()
	r.forget()
	if cookie != "" {
		_, _, _ = r.ask(http.MethodPost, "/auth/logout", nil, cookie)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (r *remote) ask(method, path string, body []byte, cookie string) (int, http.Header, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, r.target.String()+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if !r.Attach {
		request.Header.Set("Origin", r.Origin)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		request.Header.Set("Cookie", cookie)
	}
	response, err := r.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	// Read the body out so the connection is reusable, and take the session
	// before discarding the rest.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	if set := response.Header.Values("Set-Cookie"); len(set) > 0 {
		r.take(set)
	}
	return response.StatusCode, response.Header, nil
}

// hubClient refuses redirects: a gateway that answers sign-in with one is not
// the gateway this was configured to reach.
func hubClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
