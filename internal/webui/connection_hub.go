package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lesomnus/cxz/internal/connectioncatalog"
)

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
		target, err := url.Parse(r.Origin)
		if err != nil || target.Scheme == "" || target.Host == "" || target.Path != "" {
			return nil, fmt.Errorf("connection %s: origin must be scheme://host[:port] without a path", r.Name)
		}
		entry := &remote{Remote: r, target: target}
		entry.proxy = &httputil.ReverseProxy{
			Rewrite: func(p *httputil.ProxyRequest) {
				p.Out.URL.Scheme = target.Scheme
				p.Out.URL.Host = target.Host
				p.Out.Host = target.Host
				// The remote checks the exact origin it serves, and this is a
				// request it is answering, not one the browser made to it.
				p.Out.Header.Set("Origin", r.Origin)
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
				http.Error(w, "cxz connection "+entry.Name+" is unreachable", http.StatusBadGateway)
			},
			// A call may be a long-lived stream and a body may be a large file.
			FlushInterval: -1,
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
func (r *remote) signIn(w http.ResponseWriter, client *http.Client) {
	w.Header().Set("Cache-Control", "no-store")
	status, err := r.ask(client, http.MethodGet, "/auth/status", nil, r.session())
	if err != nil {
		http.Error(w, "cxz connection "+r.Name+" is unreachable", http.StatusBadGateway)
		return
	}
	if status != http.StatusUnauthorized {
		w.WriteHeader(status)
		return
	}
	r.forget()
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		http.Error(w, "cxz connection "+r.Name+" has no readable access token", http.StatusBadGateway)
		return
	}
	body, err := json.Marshal(struct {
		Token string `json:"token"`
	}{strings.TrimSpace(string(token))})
	if err != nil {
		http.Error(w, "cxz connection "+r.Name+" sign-in failed", http.StatusBadGateway)
		return
	}
	code, err := r.ask(client, http.MethodPost, "/auth/login", body, "")
	if err != nil {
		http.Error(w, "cxz connection "+r.Name+" is unreachable", http.StatusBadGateway)
		return
	}
	w.WriteHeader(code)
}

// logOut drops this gateway's session for the remote and tells the remote. The
// browser's own session with this gateway is untouched: signing out of one
// connection is not signing out of the hub.
func (r *remote) logOut(w http.ResponseWriter, client *http.Client) {
	cookie := r.session()
	r.forget()
	if cookie != "" {
		_, _ = r.ask(client, http.MethodPost, "/auth/logout", nil, cookie)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (r *remote) ask(client *http.Client, method, path string, body []byte, cookie string) (int, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, r.Origin+path, reader)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Origin", r.Origin)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		request.Header.Set("Cookie", cookie)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	// Read the body out so the connection is reusable, and take the session
	// before discarding the rest.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	if set := response.Header.Values("Set-Cookie"); len(set) > 0 {
		r.take(set)
	}
	return response.StatusCode, nil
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
