// Package hostadmin is what a web gateway may ask of the host it runs on. An
// installed gateway has neither the host's files nor its Docker, so the host
// answers, over the private socket that the configuration editor has.
//
// The gateway decides who may ask; see webui. What is served here is only what
// a browser may do at all. Nothing takes a command or a host path, and nothing
// answers with a credential.
package hostadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

const Prefix = "/host/"

// ChangeHeader is on the answer to a change and says in one line what was
// changed. It is logged, so it holds no contents and no secret.
const ChangeHeader = "Cxz-Host-Change"

// Timeout is how long a request may take, such as one that reaches every
// running project.
const Timeout = 4 * time.Minute

// Changes reports a request that needs the gateway's host_changes.
func Changes(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead
}

// Topics serves each topic at Prefix + its name, and the names of them all at
// Prefix, which is how a page knows what this version of the host has.
type Topics map[string]http.Handler

func (t Topics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, Prefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if path == "" {
		WriteJSON(w, map[string]any{"topics": append([]string{}, slices.Sorted(maps.Keys(t))...)})
		return
	}
	name, _, _ := strings.Cut(path, "/")
	topic := t[name]
	if topic == nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	if Changes(r) {
		// Not to be given up on halfway because the browser left.
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(Timeout + 10*time.Second))
	topic.ServeHTTP(w, r.WithContext(ctx))
}

// Refused is an error that is the browser's to act on, with the status that
// says so.
type Refused struct {
	Status int
	Reason string
	// Findings are what a person has to agree to before asking again.
	Findings []string
}

func (e *Refused) Error() string { return e.Reason }

// Refuse is a [Refused] as an error. The reason is told as it is: what is in it
// of an error that something on the host made goes through [Plain].
func Refuse(status int, reason string) error { return &Refused{Status: status, Reason: reason} }

// ErrSettings refuses to go on without the host's settings. What is wrong with
// them quotes them, and is said on the host.
var ErrSettings = Refuse(http.StatusConflict, "the host's settings cannot be read; run cxz edit there to see why and correct them")

// Read answers with what get returns.
func Read[T any](get func(*http.Request) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if Changes(r) {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		v, err := get(r)
		if err != nil {
			Fail(w, err)
			return
		}
		WriteJSON(w, v)
	}
}

// Change decodes the request, makes the change, and answers with what the topic
// is after it. said is for [ChangeHeader], also where the change failed halfway.
func Change[In, Out any](limit int64, change func(context.Context, In) (out Out, said string, err error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in In
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
			Fail(w, Refuse(http.StatusBadRequest, "invalid or oversized request"))
			return
		}
		out, said, err := change(r.Context(), in)
		if said != "" {
			w.Header().Set(ChangeHeader, strings.Join(strings.Fields(said), " "))
		}
		if err != nil {
			Fail(w, err)
			return
		}
		WriteJSON(w, out)
	}
}

// Fail answers with an error. It is JSON because a gateway's refusals of a
// session or a connection are told from others by being text.
func Fail(w http.ResponseWriter, err error) {
	status, body := http.StatusInternalServerError, struct {
		Message  string   `json:"message"`
		Findings []string `json:"findings,omitempty"`
	}{Message: Plain(err)}
	if refused := (*Refused)(nil); errors.As(err, &refused) {
		status, body.Message, body.Findings = refused.Status, refused.Reason, refused.Findings
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func WriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
