package webui

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostaudit"
)

// hostRoute lets the owner of an installation see and change its host's
// settings. [browserAuth.wrap] has let nobody else through: at a hub, for its
// own installation an administrator, and for a node its owner.
//
// Changing them is off unless the configuration of this gateway, not of a hub in
// front of it, has it on: a browser's session is easier to come by than a shell
// on the host.
type hostRoute struct {
	host    http.Handler // nil when there is none to ask
	changes bool
}

// hostAccess is the answer at [hostadmin.Prefix] itself.
type hostAccess struct {
	Changes bool `json:"changes"`
	// Host reports whether the helper returned its list of topics.
	Host   string   `json:"host"`
	Topics []string `json:"topics"`
	// Fixed are the topics that are not changed from where the browser is, though
	// others are.
	Fixed []string `json:"fixed,omitempty"`
}

const updatesTopic = "updates"

func (h *hostRoute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// [accessTokenRoute] does not have this route; refused here too, since it
	// must never get it.
	if _, program := tokenSession(r); program {
		http.Error(w, "an access token is not accepted for this; use the browser", http.StatusForbidden)
		return
	}
	if r.URL.Path == hostadmin.Prefix {
		if hostadmin.Changes(r) {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, h.access(r))
		return
	}
	if hostadmin.Changes(r) && !h.changes {
		hostadmin.Fail(w, hostadmin.Refuse(http.StatusForbidden, "this gateway does not change host settings; set host_changes in its web.json on the host and run cxz web up"))
		return
	}
	if hostadmin.Changes(r) && attachedRequest(r) && strings.HasPrefix(r.URL.Path, hostadmin.Prefix+updatesTopic) {
		// Whether the hub may update this installation is not the hub's to say.
		hostadmin.Fail(w, hostadmin.Refuse(http.StatusForbidden, "how this installation updates is not changed through a hub; use its own address, or cxz self-update mode on its host"))
		return
	}
	if h.host == nil {
		hostadmin.Fail(w, hostadmin.Refuse(http.StatusServiceUnavailable, "Start cxz web config-editor on the installation host."))
		return
	}
	h.host.ServeHTTP(w, r)
}

func (h *hostRoute) access(r *http.Request) hostAccess {
	out := hostAccess{Changes: h.changes, Host: "unavailable", Topics: []string{}}
	if h.host == nil {
		return out
	}
	answer := &hostAnswer{header: http.Header{}, status: http.StatusOK}
	h.host.ServeHTTP(answer, r)
	// The helper reports its topics. Only this gateway decides what the browser
	// can change, including which topics are read-only through a hub.
	var reply struct {
		Topics []string `json:"topics"`
	}
	if answer.status == http.StatusOK && json.Unmarshal(answer.body.Bytes(), &reply) == nil && reply.Topics != nil {
		out.Host, out.Topics = "ready", reply.Topics
		if attachedRequest(r) {
			out.Fixed = []string{updatesTopic}
		}
	}
	return out
}

type hostAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (a *hostAnswer) Header() http.Header         { return a.header }
func (a *hostAnswer) WriteHeader(status int)      { a.status = status }
func (a *hostAnswer) Write(p []byte) (int, error) { return a.body.Write(p) }

// changesHost reports a request to change the host's settings, at this
// installation or at a connection.
func changesHost(r *http.Request) bool {
	return hostadmin.Changes(r) && (strings.HasPrefix(r.URL.Path, hostadmin.Prefix) || strings.HasPrefix(r.URL.Path, configeditor.Prefix))
}

// audited records who changed what on a host, from where, and what came of it,
// refusals included: in the log, and in the installation's state, which outlives
// this process and its container. connection is "" for this gateway's own installation. At a
// connection it is recorded twice: here, where the person is known, and there.
func (a *browserAuth) audited(w http.ResponseWriter, r *http.Request, connection string, next http.Handler) {
	if !changesHost(r) {
		next.ServeHTTP(w, r)
		return
	}
	a.record(w, r, connection, a.actor(r), next)
}

// record is audited for a request that is known to change a host, made by who.
func (a *browserAuth) record(w http.ResponseWriter, r *http.Request, connection, who string, next http.Handler) {
	at := "this installation"
	if connection != "" {
		at = "connection " + connection
	}
	method, path := r.Method, r.URL.Path
	out := &statusRecorder{ResponseWriter: w}
	defer func() {
		what := out.Header().Get(hostadmin.ChangeHeader)
		log.Printf("cxz web: host change at %s by %s from %s: %s %q: %d %q", at, who, r.RemoteAddr, method, path, out.status, what)
		if a.audit == nil {
			return
		}
		if err := a.audit.Append(hostaudit.Entry{Time: time.Now().UTC(), At: at, Who: who, From: r.RemoteAddr, Method: method, Path: path, Status: out.status, What: what}); err != nil {
			log.Printf("cxz web: the host change above is only in this log: %v", err)
		}
	}()
	next.ServeHTTP(out, r)
}

func (a *browserAuth) actor(r *http.Request) string {
	if attachedRequest(r) {
		return "the hub it is attached to"
	}
	if s, ok := a.sessionOf(r); ok && a.members != nil {
		return "user " + s.user.ID.String()
	}
	return "its owner"
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(p)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
