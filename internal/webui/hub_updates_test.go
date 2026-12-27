package webui

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/resource"
)

// updater is a node's Manager as far as its updates go. What a real one makes of
// a request is tested where that is; here a test says what becomes of it.
type updater struct {
	resource.UnimplementedInstallationServiceServer
	mu       sync.Mutex
	status   hubupdate.Status
	hub      string // the one it agreed to
	asked    []hubupdate.Change
	requests map[uuid.UUID]*hubupdate.Progress
	recorded map[uuid.UUID]bool
	// lose has the next answer to a start lost after it was taken.
	lose bool
}

const (
	revisionA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	revisionB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func newUpdater(hub string) *updater {
	return &updater{hub: hub, requests: map[uuid.UUID]*hubupdate.Progress{}, recorded: map[uuid.UUID]bool{}, status: hubupdate.Status{
		Protocol: hubupdate.Protocol, Installation: uuid.NewString(), Mode: "hub", Channel: "edge",
		Running: hubupdate.Version{Version: "source-" + revisionA[:12], Revision: revisionA}, Available: &hubupdate.Version{Version: "source-" + revisionB[:12], Revision: revisionB},
	}}
}

func (m *updater) set(change func(*hubupdate.Status)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.status)
}

// becomes moves the request that is not over.
func (m *updater) becomes(t *testing.T, change func(*hubupdate.Progress)) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.requests {
		if !hubupdate.Over(p.State) {
			change(p)
			p.Updated = time.Now().UTC()
			if p.State == hubupdate.Succeeded {
				m.status.Running, m.status.Available = p.To, nil
			}
			return
		}
	}
	t.Error("the node has no request")
}

// starts are the requests to start that arrived.
func (m *updater) starts() (out []hubupdate.Ask) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.asked {
		if c.Start != nil {
			out = append(out, *c.Start)
		}
	}
	return out
}

func (m *updater) refuses(hub string) string {
	if m.status.Refuses != "" {
		return m.status.Refuses
	}
	if m.status.Mode != "hub" {
		return hubupdate.NotConsented
	}
	if hub != m.hub {
		return hubupdate.OtherHub
	}
	return ""
}

func (m *updater) HubUpdates(_ context.Context, r *resource.HubUpdatesRequest) (*resource.HubUpdatesReply, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var q hubupdate.Query
	if err := json.Unmarshal(r.GetQuery(), &q); err != nil {
		return nil, err
	}
	out := hubupdate.Report{Status: m.status}
	out.Refuses, out.Hub = m.refuses(q.Hub), q.Hub == m.hub
	if p := m.requests[q.ID]; p != nil {
		out.Request = p
	}
	for id, p := range m.requests {
		if q.Unrecorded && hubupdate.Over(p.State) && !m.recorded[id] {
			out.Unrecorded = append(out.Unrecorded, *p)
		}
	}
	data, err := json.Marshal(out)
	return resource.HubUpdatesReply_builder{Report: data}.Build(), err
}

func (m *updater) ChangeHubUpdate(_ context.Context, r *resource.ChangeHubUpdateRequest) (*resource.ChangeHubUpdateReply, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var c hubupdate.Change
	if err := json.Unmarshal(r.GetChange(), &c); err != nil {
		return nil, err
	}
	out := hubupdate.Answer{Running: m.status.Running}
	switch {
	case c.Start != nil:
		m.asked = append(m.asked, c)
		if p := m.requests[c.Start.ID]; p != nil {
			out.Progress, out.Again = p, true
			break
		}
		if out.Code = m.refuses(c.Hub); out.Code != "" {
			out.Reason = "not here"
			break
		}
		now := time.Now().UTC()
		p := &hubupdate.Progress{ID: c.Start.ID, By: c.Start.By, State: hubupdate.Waiting, From: m.status.Running, To: *m.status.Available, Taken: now, Updated: now, Expires: c.Start.Expires}
		m.requests[p.ID] = p
		if out.Progress = p; m.lose {
			m.lose = false
			return nil, fmt.Errorf("gone")
		}
	case c.Cancel != nil:
		m.asked = append(m.asked, c)
		p := m.requests[*c.Cancel]
		if p == nil {
			out.Code = hubupdate.Unknown
			break
		}
		if p.State == hubupdate.Waiting {
			p.State, p.Code = hubupdate.Cancelled, hubupdate.CancelledCode
		} else if p.State == hubupdate.Applying {
			out.Code = hubupdate.TooLate
			break
		}
		out.Progress = p
	}
	for _, id := range c.Recorded {
		m.recorded[id] = true
	}
	data, err := json.Marshal(out)
	return resource.ChangeHubUpdateReply_builder{Answer: data}.Build(), err
}

type updatesFixture struct {
	*nodesFixture
	state string // of the hub's record
}

// edit writes what no part of the hub does, in its own file.
func (f updatesFixture) edit(t *testing.T, change string, id uuid.UUID) {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(f.dir, "hub.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE node_updates SET `+change+` WHERE id=?`, id.String()); err != nil {
		t.Fatal(err)
	}
}

func fastUpdates(t *testing.T) {
	t.Helper()
	idle, active, sweep, recorded := updateIdle, updateActive, updateSweep, updatesRecorded
	updateIdle, updateActive, updateSweep, updatesRecorded = 20*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { updateIdle, updateActive, updateSweep, updatesRecorded = idle, active, sweep, recorded })
}

func audited(t *testing.T) (state string, configure func(*Config)) {
	t.Helper()
	state = t.TempDir()
	dir, err := hostaudit.Prepare(state)
	if err != nil {
		t.Fatal(err)
	}
	return state, func(c *Config) { c.Audit = hostaudit.Open(dir) }
}

func newUpdatesFixture(t *testing.T) updatesFixture {
	t.Helper()
	fastUpdates(t)
	state, keep := audited(t)
	return updatesFixture{newNodesFixture(t, keep), state}
}

// updateNode is a node that somebody has, and its Manager.
type updateNode struct {
	id, name, credential, state string
	manager                     *updater
}

func (f updatesFixture) node(t *testing.T, session, name string) *updateNode {
	t.Helper()
	made := f.create(t, session, name)
	return &updateNode{id: made.ID, name: name, credential: f.join(t, made.Token).Token, state: t.TempDir(), manager: newUpdater(f.url.String())}
}

// attach runs the node's gateway. A service of nil is a Manager from before there
// were any updates from a hub.
func (f updatesFixture) attach(t *testing.T, n *updateNode, service resource.InstallationServiceServer, configure ...func(*Config)) (stop func()) {
	t.Helper()
	dir, err := hostaudit.Prepare(n.state)
	if err != nil {
		t.Fatal(err)
	}
	if service == nil {
		service = resource.UnimplementedInstallationServiceServer{}
	}
	own, managerListener := grpc.NewServer(), listenLoopback(t)
	resource.RegisterInstallationServiceServer(own, service)
	go own.Serve(managerListener)
	conn, err := grpc.NewClient(managerListener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	resource.RegisterInstallationServiceServer(g, service)
	l := listenLoopback(t)
	address := l.Addr().String()
	c := Config{Listen: address, Origin: "http://" + address, Token: identityToken, Attach: &attach.Target{Origin: f.url, Token: n.credential}, Audit: hostaudit.Open(dir)}
	for _, edit := range configure {
		edit(&c)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := serve(ctx, c, conn, fstest.MapFS{"index.html": {Data: []byte("node shell")}}, testManagerRPC(t, g), func() (net.Listener, error) { return l, nil }); err != nil {
			t.Errorf("%s: %v", n.name, err)
		}
	}()
	stop = sync.OnceFunc(func() { cancel(); <-done; conn.Close(); own.Stop() })
	t.Cleanup(stop)
	return stop
}

func (f updatesFixture) updates(t *testing.T, session, query string) map[string]nodeUpdateView {
	t.Helper()
	w := f.get(updatesPath+query, session)
	var v struct{ Nodes []nodeUpdateView }
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	out := map[string]nodeUpdateView{}
	for _, n := range v.Nodes {
		out[n.ID.String()] = n
	}
	return out
}

func (f updatesFixture) until(t *testing.T, session string, n *updateNode, what string, is func(nodeUpdateView) bool) nodeUpdateView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := f.updates(t, session, "?all="+fmt.Sprint(session == f.root))[n.id]
		if is(v) {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is never %s: %+v %+v", n.name, what, v, v.Update)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f updatesFixture) known(t *testing.T, session string, n *updateNode) nodeUpdateView {
	t.Helper()
	return f.until(t, session, n, "known", func(v nodeUpdateView) bool { return v.Status != nil && v.State == "attached" })
}

func (f updatesFixture) becomes(t *testing.T, session string, n *updateNode, state string) updateView {
	t.Helper()
	return *f.until(t, session, n, state, func(v nodeUpdateView) bool { return v.Update != nil && v.Update.State == state }).Update
}

type startedView struct {
	Code, Reason string
	Batch        string
	Updates      []updateView
	LeftOut      []leftOut `json:"left_out"`
}

func (f updatesFixture) start(t *testing.T, session, body string) (*httptest.ResponseRecorder, startedView) {
	t.Helper()
	w := f.ask(http.MethodPost, updatesPath, body, session)
	var v startedView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return w, v
}

func (f updatesFixture) one(t *testing.T, session string, n *updateNode) (*httptest.ResponseRecorder, startedView) {
	t.Helper()
	return f.start(t, session, `{"node":"`+n.id+`","to":"latest"}`)
}

func kept(t *testing.T, state string) []hostaudit.Entry {
	t.Helper()
	out, err := hostaudit.Read(state, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func waitKept(t *testing.T, state, what string) hostaudit.Entry {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		all := kept(t, state)
		if i := slices.IndexFunc(all, func(e hostaudit.Entry) bool { return strings.Contains(e.What, what) }); i >= 0 {
			return all[i]
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %q in %+v", what, all)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Every way a node can be set, and everybody who may ask.
func TestWhoMayHaveWhichNodeUpdated(t *testing.T) {
	f := newUpdatesFixture(t)
	token := f.makeToken(t, f.alice, `{"name":"ci"}`)
	adminToken := f.makeToken(t, f.root, `{"name":"ci"}`)
	n := f.node(t, f.alice, "box")
	f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	body := `{"node":"` + n.id + `"}`
	for _, mode := range []string{"self", "manual", "hub"} {
		n.manager.set(func(s *hubupdate.Status) { s.Mode = mode })
		for _, who := range []struct {
			name, session, program string
			may                    bool
		}{
			{"nobody", "", "", false}, {"another user", f.bob, "", false}, {"the owner's token", "", token.Token, false}, {"an administrator's token", "", adminToken.Token, false},
			{"the owner", f.alice, "", true}, {"an administrator", f.root, "", true},
		} {
			before := len(n.manager.starts())
			var w *httptest.ResponseRecorder
			if who.program != "" {
				w = f.program(t.Context(), http.MethodPost, updatesPath, who.program)
			} else {
				w = f.ask(http.MethodPost, updatesPath, body, who.session)
			}
			want := map[bool]int{true: http.StatusConflict, false: http.StatusNotFound}[who.may]
			switch {
			case who.name == "nobody":
				want = http.StatusUnauthorized
			case who.program != "":
				want = http.StatusForbidden
			case who.may && mode == "hub":
				want = http.StatusCreated
			}
			if w.Code != want {
				t.Fatalf("%s, %s: %d %s", mode, who.name, w.Code, w.Body)
			}
			if want == http.StatusConflict && !strings.Contains(w.Body.String(), `"not_consented"`) {
				t.Errorf("%s, %s: %s", mode, who.name, w.Body)
			}
			if want != http.StatusCreated {
				if got := len(n.manager.starts()); got != before {
					t.Fatalf("%s, %s: the node was asked", mode, who.name)
				}
				continue
			}
			f.becomes(t, f.alice, n, hubupdate.Waiting)
			by := n.manager.starts()[before].By
			if admin := strings.Contains(by, "an administrator of the hub"); admin != (who.name == "an administrator") || !strings.HasPrefix(by, "user ") {
				t.Error(by)
			}
			n.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Failed })
			f.becomes(t, f.alice, n, hubupdate.Failed)
		}
	}
	// A program sees what a person does.
	if w := f.program(t.Context(), http.MethodGet, updatesPath, token.Token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), n.id) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := f.updates(t, f.bob, ""); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if w := f.get(updatesPath+"?all=true", f.alice); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	if w, _ := f.start(t, f.alice, `{"all":true,"everybody":true}`); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	if v := f.updates(t, f.root, "?all=true")[n.id]; v.Owner == nil || v.Owner.Email != "alice@example.com" {
		t.Fatalf("%+v", v)
	}
	refusals := 0
	for _, e := range kept(t, f.state) {
		if strings.Contains(fmt.Sprint(e), hubstore.AccessTokenPrefix) || strings.Contains(fmt.Sprint(e), n.credential) {
			t.Error("a secret in the record", e)
		}
		if e.Status >= 400 && e.What != "" && e.Refused {
			refusals++
		}
	}
	if refusals < 7 {
		t.Error("refusals are not kept:", refusals)
	}
	tokens := 0
	for _, e := range kept(t, f.state) {
		if strings.Contains(e.Who, "access token ") {
			tokens++
		}
	}
	if tokens != 6 {
		t.Error("what tokens tried is not kept:", tokens)
	}
}

func TestAnUpdateIsFollowedAndKeptOnBothSides(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	w, started := f.one(t, f.alice, n)
	if w.Code != http.StatusCreated || len(started.Updates) != 1 || started.Updates[0].State != updatePending || time.Until(started.Updates[0].Expires) > hubupdate.Lifetime {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if again, v := f.one(t, f.root, n); again.Code != http.StatusConflict || v.Code != hubupdate.Busy {
		t.Fatalf("%d %s", again.Code, again.Body)
	}
	f.becomes(t, f.alice, n, hubupdate.Waiting)
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.Turns, p.Code = 3, hubupdate.Turns })
	f.until(t, f.alice, n, "waiting for 3 turns", func(v nodeUpdateView) bool { return v.Update.Turns == 3 })
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.State, p.Turns = hubupdate.Applying, 0 })
	f.becomes(t, f.alice, n, hubupdate.Applying)
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Succeeded })
	done := f.becomes(t, f.alice, n, hubupdate.Succeeded)
	if done.From != "source-"+revisionA[:12] || done.To != "source-"+revisionB[:12] || done.Finished == nil || done.ID != started.Updates[0].ID {
		t.Fatalf("%+v", done)
	}
	f.until(t, f.alice, n, "at the new version", func(v nodeUpdateView) bool { return v.Status.Running.Revision == revisionB })
	asks := n.manager.starts()
	if len(asks) != 1 || asks[0].Installation != n.manager.status.Installation || asks[0].Target != "latest" {
		t.Fatalf("%+v", asks)
	}

	id := done.ID.String()
	from, to := "source-"+revisionA[:12], "source-"+revisionB[:12]
	for _, want := range []struct{ state, at, who, what string }{
		{f.state, "node " + n.id, "user ", "update " + from + " to latest asked for, request " + id},
		{f.state, "node " + n.id, "user ", "update " + from + " to " + to + " succeeded, request " + id},
		{n.state, "this installation", "the hub " + f.url.String() + " for user ", "update " + from + " to " + to + " accepted, request " + id},
		{n.state, "this installation", "the hub " + f.url.String() + " for user ", "update " + from + " to " + to + " succeeded, request " + id},
	} {
		e := waitKept(t, want.state, want.what)
		if e.At != want.at || !strings.HasPrefix(e.Who, want.who) || e.Time.IsZero() {
			t.Errorf("%+v", e)
		}
	}
	time.Sleep(50 * time.Millisecond)
	for _, state := range []string{f.state, n.state} {
		results := 0
		for _, e := range kept(t, state) {
			if strings.Contains(e.What, " succeeded") {
				results++
			}
			if text := fmt.Sprint(e); strings.Contains(text, n.credential) || strings.Contains(text, identityToken) {
				t.Error("a secret in the record", text)
			}
		}
		if results != 1 {
			t.Errorf("the result is kept %d times", results)
		}
	}
}

func TestAnAwayNodeIsAskedWhenItIsBack(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	stop := f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	stop()
	f.waitState(t, f.alice, n.id, "detached")
	if w, _ := f.one(t, f.alice, n); w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body)
	}
	time.Sleep(50 * time.Millisecond)
	if v := f.updates(t, f.alice, "")[n.id]; v.Update.State != updatePending || v.Status == nil {
		t.Fatalf("%+v", v.Update)
	}
	// Its answer is lost: it is asked for the same once more, not for another.
	n.manager.lose = true
	stop = f.attach(t, n, n.manager)
	f.becomes(t, f.alice, n, hubupdate.Waiting)
	for _, a := range n.manager.starts() {
		if a.ID != n.manager.starts()[0].ID {
			t.Fatal("two requests of one")
		}
	}
	// It goes away while its Manager is replaced, and has done it when it is back.
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Applying })
	f.becomes(t, f.alice, n, hubupdate.Applying)
	stop()
	f.waitState(t, f.alice, n.id, "detached")
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Succeeded })
	asked := len(n.manager.starts())
	f.attach(t, n, n.manager)
	f.becomes(t, f.alice, n, hubupdate.Succeeded)
	if len(n.manager.starts()) != asked {
		t.Fatal("it was asked again")
	}
}

func TestARequestIsTakenBackOrExpires(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	stop := f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	stop()
	f.waitState(t, f.alice, n.id, "detached")
	cancel := func(session string, id uuid.UUID) int {
		return f.ask(http.MethodDelete, updatesPath+"/"+id.String(), "", session).Code
	}
	_, started := f.one(t, f.alice, n)
	id := started.Updates[0].ID
	if code := cancel(f.bob, id); code != http.StatusNotFound {
		t.Fatal("somebody else took it back:", code)
	}
	token := f.makeToken(t, f.alice, `{"name":"ci"}`)
	if w := f.program(t.Context(), http.MethodDelete, updatesPath+"/"+id.String(), token.Token); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	if code := cancel(f.alice, id); code != http.StatusAccepted {
		t.Fatal(code)
	}
	f.becomes(t, f.alice, n, hubupdate.Cancelled)
	if code := cancel(f.alice, id); code != http.StatusNotFound {
		t.Fatal(code)
	}

	// One whose day is over is not sent when the node is back.
	_, started = f.one(t, f.alice, n)
	f.edit(t, "date_expires=date_created", started.Updates[0].ID)
	f.becomes(t, f.alice, n, hubupdate.Expired)
	f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	time.Sleep(50 * time.Millisecond)
	if asks := n.manager.starts(); len(asks) != 0 {
		t.Fatalf("%+v", asks)
	}

	// One the node has is taken back there, unless it has begun.
	_, started = f.one(t, f.alice, n)
	f.becomes(t, f.alice, n, hubupdate.Waiting)
	cancel(f.root, started.Updates[0].ID)
	f.becomes(t, f.alice, n, hubupdate.Cancelled)
	_, started = f.one(t, f.alice, n)
	f.becomes(t, f.alice, n, hubupdate.Waiting)
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Applying })
	f.becomes(t, f.alice, n, hubupdate.Applying)
	cancel(f.alice, started.Updates[0].ID)
	f.until(t, f.alice, n, "too late", func(v nodeUpdateView) bool { return v.Update.Code == hubupdate.TooLate && !v.Update.Cancelling })
	n.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Succeeded })
	f.becomes(t, f.alice, n, hubupdate.Succeeded)
}

func TestASequenceIsOneAtATimeAndStopsAtAFailure(t *testing.T) {
	f := newUpdatesFixture(t)
	var nodes []*updateNode
	for _, name := range []string{"one", "two", "three", "by-itself"} {
		n := f.node(t, f.alice, name)
		if name == "by-itself" {
			n.manager.status.Mode = "self"
		}
		f.attach(t, n, n.manager)
		f.known(t, f.alice, n)
		nodes = append(nodes, n)
	}
	away := f.node(t, f.alice, "away")
	stop := f.attach(t, away, away.manager)
	f.known(t, f.alice, away)
	stop()
	f.waitState(t, f.alice, away.id, "detached")
	theirs := f.node(t, f.bob, "theirs")
	f.attach(t, theirs, theirs.manager)
	f.known(t, f.bob, theirs)

	w, started := f.start(t, f.alice, `{"all":true}`)
	if w.Code != http.StatusCreated || len(started.Updates) != 4 || started.Batch == "" || len(started.LeftOut) != 1 || started.LeftOut[0].Name != "by-itself" || started.LeftOut[0].Code != hubupdate.NotConsented {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	at := func() (busy []*updateNode) {
		for _, n := range nodes[:3] {
			if len(n.manager.starts()) > 0 {
				busy = append(busy, n)
			}
		}
		return busy
	}
	var first *updateNode
	for deadline := time.Now().Add(10 * time.Second); first == nil; time.Sleep(5 * time.Millisecond) {
		if b := at(); len(b) > 0 {
			first = b[0]
		} else if time.Now().After(deadline) {
			t.Fatal("none was asked")
		}
	}
	time.Sleep(100 * time.Millisecond)
	if b := at(); len(b) != 1 {
		t.Fatalf("%d at once", len(b))
	}
	first.manager.becomes(t, func(p *hubupdate.Progress) { p.State = hubupdate.Succeeded })
	f.becomes(t, f.alice, first, hubupdate.Succeeded)
	var second, third *updateNode
	for deadline := time.Now().Add(10 * time.Second); second == nil; time.Sleep(5 * time.Millisecond) {
		for _, n := range at() {
			if n != first {
				second = n
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the next was not asked")
		}
	}
	for _, n := range nodes[:3] {
		if n != first && n != second {
			third = n
		}
	}
	f.becomes(t, f.alice, second, hubupdate.Waiting)
	second.manager.becomes(t, func(p *hubupdate.Progress) {
		p.State, p.Code, p.Reason = hubupdate.Failed, hubupdate.RolledBack, "it did not start"
	})
	if v := f.becomes(t, f.alice, second, hubupdate.Failed); v.Reason != "it did not start" {
		t.Fatalf("%+v", v)
	}
	for _, n := range []*updateNode{third, away} {
		if v := f.becomes(t, f.alice, n, updateSkipped); v.Code != hubupdate.Stopped || !strings.Contains(v.Reason, second.name) || len(n.manager.starts()) != 0 {
			t.Fatalf("%+v", v)
		}
	}
	if len(theirs.manager.starts()) != 0 {
		t.Fatal("somebody else's node was asked")
	}
	waitKept(t, f.state, "the sequence was stopped because the update of "+second.name+" was not successful")

	// What is left of one is taken back as a whole, by an administrator too.
	second.manager.set(func(s *hubupdate.Status) { s.Mode = "manual" })
	for _, n := range []*updateNode{first, third} {
		n.manager.set(func(s *hubupdate.Status) {
			s.Available = &hubupdate.Version{Version: "source-cccccccccccc", Revision: strings.Repeat("c", 40)}
		})
	}
	f.until(t, f.alice, second, "not agreeing", func(v nodeUpdateView) bool { return v.Status.Refuses == hubupdate.NotConsented })
	w, started = f.start(t, f.root, `{"all":true,"everybody":true,"to":"@edge"}`)
	if w.Code != http.StatusCreated || len(started.Updates) != 4 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := f.ask(http.MethodDelete, updatesPath+"/sequence/"+started.Batch, "", f.root); w.Code != http.StatusAccepted {
		t.Fatal(w.Code)
	}
	for _, n := range []*updateNode{first, third, away, theirs} {
		f.becomes(t, f.root, n, hubupdate.Cancelled)
	}
}

func TestANodesRefusalIsShown(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	stop := f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	stop()
	f.waitState(t, f.alice, n.id, "detached")
	f.one(t, f.alice, n)
	n.manager.set(func(s *hubupdate.Status) { s.Mode = "self" })
	f.attach(t, n, n.manager)
	if v := f.becomes(t, f.alice, n, updateRefused); v.Code != hubupdate.NotConsented || v.Finished == nil {
		t.Fatalf("%+v", v)
	}
	if e := waitKept(t, n.state, "refused"); !e.Refused || !strings.Contains(e.What, "to latest refused: not here") {
		t.Fatalf("%+v", e)
	}
	if e := waitKept(t, f.state, "refused"); !e.Refused || e.At != "node "+n.id {
		t.Fatalf("%+v", e)
	}
}

// Whoever asked may have lost what they had by the time the node is back.
func TestARequestIsAsGoodAsWhoMadeIt(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	stop := f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	stop()
	f.waitState(t, f.alice, n.id, "detached")
	_, started := f.one(t, f.alice, n)
	store := f.auth(t)
	// As if somebody who is no administrator any more had asked for it.
	bob := ""
	users, err := store.Users(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.Email == "bob@example.com" {
			bob = u.ID.String()
		}
	}
	f.edit(t, "requester='"+bob+"'", started.Updates[0].ID)
	f.attach(t, n, n.manager)
	if v := f.until(t, f.alice, n, "refused", func(v nodeUpdateView) bool { return v.Update.Finished != nil }).Update; v.State != updateRefused || v.Code != hubupdate.Requester || len(n.manager.starts()) != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestARequestIsForTheInstallationItWasMadeFor(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	stop := f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	stop()
	f.waitState(t, f.alice, n.id, "detached")
	f.one(t, f.alice, n)
	n.manager = newUpdater(f.url.String()) // another machine, as this node
	f.attach(t, n, n.manager)
	if v := f.becomes(t, f.alice, n, updateRefused); v.Code != hubupdate.OtherNode || len(n.manager.starts()) != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestAnOlderNodeIsToldApart(t *testing.T) {
	f := newUpdatesFixture(t)
	for name, service := range map[string]resource.InstallationServiceServer{
		"with-a-version": &olderInstallation{}, "without": nil, "kubernetes": &olderInstallation{kubernetes: true},
	} {
		n := f.node(t, f.alice, name)
		f.attach(t, n, service, func(c *Config) {
			if name == "without" {
				c.Audit = nil
			}
		})
		v := f.known(t, f.alice, n)
		want := map[bool]string{true: hubupdate.Deployment, false: hubupdate.TooOld}[name == "kubernetes"]
		if v.Status.Refuses != want || (v.Status.Running.Version == "v1.0.0") != (name != "without") {
			t.Fatalf("%s: %+v", name, v.Status)
		}
		w, said := f.one(t, f.alice, n)
		if w.Code != http.StatusConflict || said.Code != want {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		if want == hubupdate.TooOld && said.Reason != "this node is too old to be updated from the hub" {
			t.Error(said.Reason)
		}
	}
	if w, said := f.start(t, f.alice, `{"all":true}`); w.Code != http.StatusConflict || len(said.LeftOut) != 3 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// olderInstallation says its version, which is all there was before this.
type olderInstallation struct {
	resource.UnimplementedInstallationServiceServer
	kubernetes bool
}

func (o *olderInstallation) Version(context.Context, *resource.EngineRequest) (*resource.InstallationVersion, error) {
	v := resource.InstallationVersion_builder{Version: new("v1.0.0"), Revision: new(revisionA), InstallationId: new("older")}
	if o.kubernetes {
		v.ProjectBackend = new("kubernetes")
	}
	return v.Build(), nil
}

// An older gateway has no such path and answers it with its page or not at all.
func TestAnOlderGatewayIsToldApart(t *testing.T) {
	f := newUpdatesFixture(t)
	for name, answer := range map[string]http.HandlerFunc{
		"page":    func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "text/html") },
		"nothing": http.NotFound,
		"refuses": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusMethodNotAllowed) },
	} {
		n := f.node(t, f.alice, name)
		g := grpc.NewServer()
		resource.RegisterInstallationServiceServer(g, &olderInstallation{})
		rpc := testManagerRPC(t, g)
		served := attach.Server(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == hubupdate.Path {
				answer(w, r)
				return
			}
			rpc.ServeHTTP(w, r)
		}))
		l := attach.Listen(attach.Target{Origin: f.url, Token: n.credential}, func(error) {})
		go served.Serve(l)
		if v := f.known(t, f.alice, n); v.Status.Refuses != hubupdate.TooOld || v.Status.Running.Version != "v1.0.0" {
			t.Errorf("%s: %+v", name, v.Status)
		}
		l.Close()
		served.Close()
	}
}

func TestNothingButTheHubReachesANodesUpdates(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	f.attach(t, n, n.manager)
	f.known(t, f.alice, n)
	ask, _ := json.Marshal(hubupdate.Ask{ID: uuid.New(), Installation: n.manager.status.Installation, Target: "latest", By: "user me", Issued: time.Now(), Expires: time.Now().Add(time.Hour)})
	token := f.makeToken(t, f.alice, `{"name":"ci"}`)
	for _, path := range []string{hubupdate.Path, "/c/@box" + hubupdate.Path, "/c/" + n.id + hubupdate.Path, "/c/@box/c/@box" + hubupdate.Path,
		"/c/@box" + resource.InstallationService_ChangeHubUpdate_FullMethodName, "/c/@box/rpc-stream" + resource.InstallationService_ChangeHubUpdate_FullMethodName,
		"/c/@box" + resource.InstallationService_HubUpdates_FullMethodName} {
		for name, w := range map[string]*httptest.ResponseRecorder{
			"owner": f.ask(http.MethodPost, path, string(ask), f.alice, "Content-Type", "application/json"),
			"token": f.program(t.Context(), http.MethodPost, path, token.Token, "Content-Type", "application/json"),
		} {
			if w.Code < 400 {
				t.Errorf("%s, %s: %d %s", name, path, w.Code, w.Body)
			}
		}
	}
	if got := n.manager.starts(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	// And at the node's own origin there is no such page, signed in or not.
	h, stop, err := Handler(Config{Listen: "127.0.0.1:7350", Origin: identityOrigin, Token: identityToken, Attach: &attach.Target{Origin: f.url, Token: n.credential}}, nil, fstest.MapFS{"index.html": {Data: []byte("shell")}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	own := &identityFixture{handler: h}
	if w := own.ask(http.MethodPost, hubupdate.Path, string(ask), own.token(t)); w.Code < 400 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// How a node updates is not the hub's to say, so a browser cannot change it
// through one, even where the host's other settings may be.
func TestTheHubDoesNotSetHowANodeUpdates(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	var changed []string
	topic := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if hostadmin.Changes(r) {
				changed = append(changed, name)
			}
		}
	}
	f.attach(t, n, n.manager, func(c *Config) {
		c.Host, c.HostChanges = hostadmin.Topics{"updates": topic("updates"), "thing": topic("thing")}, true
	})
	f.known(t, f.alice, n)
	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete} {
		if w := f.ask(method, "/c/@box/host/updates", `{"mode":"hub"}`, f.alice); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", method, w.Code, w.Body)
		}
	}
	if w := f.get("/c/@box/host/updates", f.alice); w.Code != http.StatusOK {
		t.Error("it cannot be read:", w.Code)
	}
	if w := f.ask(http.MethodPut, "/c/@box"+hostThing, `{}`, f.alice); w.Code != http.StatusOK || !slices.Equal(changed, []string{"thing"}) {
		t.Error(w.Code, changed)
	}
	if w := f.get("/c/@box"+hostadmin.Prefix, f.alice); !strings.Contains(w.Body.String(), `"fixed":["updates"]`) {
		t.Error(w.Body)
	}
}

func TestRequestsToUpdateAreChecked(t *testing.T) {
	f := newUpdatesFixture(t)
	n := f.node(t, f.alice, "box")
	starts := updateStarts
	updateStarts = 12
	t.Cleanup(func() { updateStarts = starts })
	for _, body := range []string{"", "{", `{}`, `{"node":"` + n.id + `","all":true}`, `{"node":"x"}`, `{"everybody":true}`, `{"all":true,"image":"evil"}`,
		`{"all":true,"to":"https://evil.example/x"}`, `{"all":true,"to":"../v1.0.0"}`, `{"all":true,"to":"v1.0.0/../.."}`, `{"all":true} {}`} {
		if w, v := f.start(t, f.alice, body); w.Code != http.StatusBadRequest || v.Code != hubupdate.Invalid {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	f.start(t, f.alice, "{}")
	if w, v := f.start(t, f.alice, `{"all":true}`); w.Code != http.StatusTooManyRequests || v.Code != hubupdate.RateLimited || w.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w, _ := f.start(t, f.bob, `{"all":true}`); w.Code != http.StatusConflict {
		t.Fatal("one user's requests count for another:", w.Code)
	}
	// Another site cannot have a browser do it.
	if w := f.ask(http.MethodPost, updatesPath, `{"all":true}`, f.bob, "Origin", "https://evil.example"); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}

// What a hub was asked for is there after it was replaced.
func TestRequestsSurviveTheHub(t *testing.T) {
	fastUpdates(t)
	dir := t.TempDir()
	f := updatesFixture{startNodesHub(t, Identity{TokenLogin: true}, dir), ""}
	root := f.token(t)
	n := f.node(t, root, "box")
	stop := f.attach(t, n, n.manager)
	f.root = root
	f.known(t, root, n)
	stop()
	f.waitState(t, root, n.id, "detached")
	_, started := f.one(t, root, n)
	f.stop()
	again := updatesFixture{startNodesHub(t, Identity{TokenLogin: true}, dir), ""}
	again.root = again.token(t)
	v := again.updates(t, again.root, "")[n.id]
	if v.Update == nil || v.Update.ID != started.Updates[0].ID || v.Update.State != updatePending || v.Status == nil || v.Status.Running.Revision != revisionA {
		t.Fatalf("%+v", v)
	}
	n.manager.hub = again.url.String()
	again.attach(t, n, n.manager)
	again.becomes(t, again.root, n, hubupdate.Waiting)
	if got := n.manager.starts(); len(got) != 1 || got[0].ID != started.Updates[0].ID {
		t.Fatalf("%+v", got)
	}
}
