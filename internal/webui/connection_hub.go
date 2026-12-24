package webui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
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
	remotes map[string]*remote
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

	mu     sync.Mutex
	cookie string
}

func newHub(remotes []connectioncatalog.Remote, prefix func(*remote) string) (*hub, error) {
	h := &hub{remotes: map[string]*remote{}}
	for _, r := range remotes {
		if r.Name == "" {
			continue
		}
		if _, exists := h.remotes[r.Name]; exists {
			continue
		}
		entry := &remote{Remote: r, client: hubClient()}
		if r.Attach {
			if r.Origin != "" {
				return nil, fmt.Errorf("connection %s: an attached connection dials in and has no origin", r.Name)
			}
			// The remote serves this connection as trusted, whatever it is
			// called; the name only has to be a valid authority.
			entry.target = &url.URL{Scheme: "http", Host: r.Name}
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
				// attached remote checks no origin: the connection is the
				// credential.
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
					res.Header.Set("Location", prefix(entry)+location)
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
		h.remotes[r.Name] = entry
	}
	return h, nil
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
	if found == nil {
		http.Error(w, "unknown attach credential", http.StatusUnauthorized)
		return
	}
	conn, err := attach.Accept(w, r)
	if err != nil {
		return
	}
	if err = found.slot.Attach(conn); err != nil {
		log.Printf("cxz web: connection %s: attach: %v", found.Name, err)
		return
	}
	log.Printf("cxz web: connection %s attached from %s", found.Name, r.RemoteAddr)
}

func (h *hub) close() {
	if h == nil {
		return
	}
	for _, r := range h.remotes {
		if r.slot != nil {
			r.slot.Close()
		}
	}
}

// ServeHTTP answers a request scoped to this connection.
func (r *remote) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r.detached() {
		r.unreachable(w, attach.ErrNotAttached)
		return
	}
	r.proxy.ServeHTTP(w, req)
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
		http.Error(w, "cxz connection "+r.Name+" is not attached", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set(connectionStateHeader, connectionUnreachable)
	http.Error(w, "cxz connection "+r.Name+" is unreachable", http.StatusBadGateway)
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
// stays on this side.
func (r *remote) signIn(w http.ResponseWriter) {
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
		r.identify(w, header, nil)
		w.WriteHeader(status)
		return
	}
	if r.slot != nil {
		// An attached remote serves this gateway as signed in. Refusing it
		// means it does not take this connection as its hub, and the token
		// here is an attach credential, not one to sign in with.
		http.Error(w, "cxz connection "+r.Name+" refused this gateway", http.StatusBadGateway)
		return
	}
	r.forget()
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		http.Error(w, "cxz connection "+r.Name+" has no readable access token", http.StatusBadGateway)
		return
	}
	trimmed := strings.TrimSpace(string(token))
	body, err := json.Marshal(struct {
		Token string `json:"token"`
	}{trimmed})
	if err != nil {
		http.Error(w, "cxz connection "+r.Name+" sign-in failed", http.StatusBadGateway)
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
		http.Error(w, "cxz could not sign in to connection "+r.Name+"; check its gateway and access token", http.StatusBadGateway)
		return
	}
	r.identify(w, header, []byte(trimmed))
	w.WriteHeader(code)
}

// identify passes on the connection's identity, which partitions the browser's
// read caches: two connections' records must not land in one cache. A gateway
// that reports none leaves it to be derived from the credential this one holds,
// so the partition still exists and still differs per connection.
func (r *remote) identify(w http.ResponseWriter, header http.Header, token []byte) {
	if identity := header.Get("Payday-Identity"); identity != "" {
		w.Header().Set("Payday-Identity", identity)
		return
	}
	if token == nil {
		raw, err := os.ReadFile(r.TokenFile)
		if err != nil {
			return
		}
		token = []byte(strings.TrimSpace(string(raw)))
	}
	secret := sha256.Sum256(token)
	derived := sha256.Sum256(append([]byte("cxz.web.cache:"), secret[:]...))
	w.Header().Set("Payday-Identity", hex.EncodeToString(derived[:16]))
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
