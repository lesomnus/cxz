package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/resource"
)

// updatesRecorded is how often this gateway looks for results that are not in
// the host's record yet.
var updatesRecorded = 30 * time.Second

// nodeUpdates is what this gateway answers the hub it is attached to about
// updating this installation. It decides nothing: the Manager does, and is told
// which hub asks by this gateway, not by the hub.
type nodeUpdates struct {
	client resource.InstallationServiceClient // nil without a Manager to ask
	hub    string
	audit  *hostaudit.Log
}

func newNodeUpdates(c Config, conn grpc.ClientConnInterface) *nodeUpdates {
	if c.Attach == nil {
		return nil
	}
	v := &nodeUpdates{audit: c.Audit}
	// One that is not readable is no hub that was agreed to.
	v.hub, _ = attach.ParseOrigin(c.Attach.Origin.String())
	if conn != nil {
		v.client = resource.NewInstallationServiceClient(conn)
	}
	return v
}

type updateRefusal struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
	Later  bool   `json:"later,omitempty"`
}

func answerUpdate(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP is reached by the hub only, see [attachedRequest], and never by what
// a browser sent the hub, which passes nothing on to this path.
func (n *nodeUpdates) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if n == nil || n.hub == "" || !attachedRequest(r) {
		http.NotFound(w, r)
		return
	}
	if n.client == nil {
		answerUpdate(w, http.StatusServiceUnavailable, updateRefusal{hubupdate.Busy, "this gateway has no Manager to ask", true})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, hubupdate.Most)
	switch r.Method {
	case http.MethodGet:
		id, err := uuid.Parse(r.URL.Query().Get("id"))
		if r.URL.Query().Get("id") != "" && err != nil {
			answerUpdate(w, http.StatusBadRequest, updateRefusal{Code: hubupdate.Invalid, Reason: "the request's id is not one"})
			return
		}
		report, err := n.report(r.Context(), hubupdate.Query{Hub: n.hub, ID: id})
		if err != nil {
			n.failed(w, err)
			return
		}
		answerUpdate(w, http.StatusOK, report.Status)
	case http.MethodPost:
		var ask hubupdate.Ask
		if err := hubupdate.Decode(r.Body, &ask); err != nil {
			n.refused(w, r, "", ask.Target, hubupdate.Answer{Code: hubupdate.Invalid, Reason: err.Error()})
			return
		}
		answer, err := n.change(r.Context(), hubupdate.Change{Hub: n.hub, Start: &ask})
		if err != nil {
			n.failed(w, err)
			return
		}
		if answer.Progress == nil {
			n.refused(w, r, ask.By, ask.Target, answer)
			return
		}
		if !answer.Again {
			n.note(hostaudit.Entry{Who: n.who(ask.By), From: r.RemoteAddr, Method: r.Method, Status: http.StatusAccepted,
				What: fmt.Sprintf("update %s to %s accepted, request %s", answer.Progress.From.Named(), answer.Progress.To.Named(), ask.ID)})
		}
		answerUpdate(w, http.StatusAccepted, answer)
	case http.MethodDelete:
		var v struct {
			ID uuid.UUID `json:"id"`
			By string    `json:"by"`
		}
		if err := hubupdate.Decode(r.Body, &v); err != nil || v.ID == uuid.Nil {
			answerUpdate(w, http.StatusBadRequest, updateRefusal{Code: hubupdate.Invalid, Reason: "the request is not readable"})
			return
		}
		answer, err := n.change(r.Context(), hubupdate.Change{Hub: n.hub, Cancel: &v.ID, By: hubupdate.Plain(v.By)})
		if err != nil {
			n.failed(w, err)
			return
		}
		code := http.StatusOK
		if answer.Later {
			code = http.StatusServiceUnavailable
		} else if answer.Progress == nil {
			code = http.StatusConflict
		}
		answerUpdate(w, code, answer)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// failed answers for a Manager that did not.
func (n *nodeUpdates) failed(w http.ResponseWriter, err error) {
	if status.Code(err) == codes.Unimplemented {
		answerUpdate(w, http.StatusNotImplemented, updateRefusal{Code: hubupdate.TooOld, Reason: "this installation's Manager is too old to be updated from the hub"})
		return
	}
	answerUpdate(w, http.StatusServiceUnavailable, updateRefusal{hubupdate.Busy, hubupdate.Plain(hostadmin.Plain(fmt.Errorf("%s", status.Convert(err).Message()))), true})
}

func (n *nodeUpdates) refused(w http.ResponseWriter, r *http.Request, by, target string, answer hubupdate.Answer) {
	code := http.StatusConflict
	if answer.Later {
		code = http.StatusServiceUnavailable
	} else {
		n.note(hostaudit.Entry{Who: n.who(by), From: r.RemoteAddr, Method: r.Method, Status: code, Refused: true,
			What: fmt.Sprintf("update %s to %s refused: %s", answer.Running.Named(), shownTarget(target), answer.Reason)})
	}
	answerUpdate(w, code, answer)
}

// shownTarget is a target for the record, which may be anything somebody sent.
func shownTarget(target string) string {
	if hubupdate.ValidTarget(target) != nil {
		return "something that is no version"
	}
	return target
}

func (n *nodeUpdates) who(by string) string {
	if by == "" {
		return "the hub " + n.hub
	}
	return "the hub " + n.hub + " for " + strings.ToValidUTF8(by, "?")
}

func (n *nodeUpdates) note(e hostaudit.Entry) bool {
	return keepUpdate(n.audit, "this installation", e)
}

// keepUpdate writes an entry about an update to the log and to the record that
// outlives it, and reports whether it is there, or whether there is none to be.
func keepUpdate(audit *hostaudit.Log, at string, e hostaudit.Entry) bool {
	e.At, e.Path = at, hubupdate.Path
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	log.Printf("cxz web: at %s by %s from %s: %d %q", e.At, e.Who, e.From, e.Status, e.What)
	if audit == nil {
		return true
	}
	if err := audit.Append(e); err != nil {
		log.Printf("cxz web: the update above is only in this log: %v", err)
		return false
	}
	return true
}

func (n *nodeUpdates) report(ctx context.Context, q hubupdate.Query) (hubupdate.Report, error) {
	var out hubupdate.Report
	data, err := json.Marshal(q)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := n.client.HubUpdates(ctx, resource.HubUpdatesRequest_builder{Query: data}.Build())
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(res.GetReport(), &out)
}

func (n *nodeUpdates) change(ctx context.Context, c hubupdate.Change) (hubupdate.Answer, error) {
	var out hubupdate.Answer
	data, err := json.Marshal(c)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := n.client.ChangeHubUpdate(ctx, resource.ChangeHubUpdateRequest_builder{Change: data}.Build())
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(res.GetAnswer(), &out)
}

// run keeps the results of requests in the host's record. The Manager has them:
// it is replaced meanwhile, and so may this gateway be, whose directory the
// record is in.
func (n *nodeUpdates) run(ctx context.Context) {
	if n == nil || n.client == nil || n.hub == "" {
		return
	}
	tick := time.NewTicker(updatesRecorded)
	defer tick.Stop()
	for {
		n.record(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (n *nodeUpdates) record(ctx context.Context) {
	report, err := n.report(ctx, hubupdate.Query{Hub: n.hub, Unrecorded: true})
	if err != nil {
		return // An older Manager has none, and one that is away has them later.
	}
	for _, p := range report.Unrecorded {
		if !n.note(updateResult(p, n.who(p.By))) {
			return
		}
		if _, err = n.change(ctx, hubupdate.Change{Hub: n.hub, Recorded: []uuid.UUID{p.ID}}); err != nil {
			return
		}
	}
}

func updateResult(p hubupdate.Progress, who string) hostaudit.Entry {
	what := fmt.Sprintf("update %s to %s %s", p.From.Named(), p.To.Named(), p.State)
	if p.Reason != "" {
		what += ": " + p.Reason
	}
	code := http.StatusOK
	if p.State != hubupdate.Succeeded {
		code = http.StatusConflict
	}
	return hostaudit.Entry{Time: p.Updated, Who: who, Method: http.MethodPost, Status: code, What: what + ", request " + p.ID.String()}
}
