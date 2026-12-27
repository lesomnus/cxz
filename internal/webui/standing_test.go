package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubtest"
)

// logs is what is logged from here to the end of the test.
type logs struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func captureLogs(t *testing.T) *logs {
	l := &logs{}
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return l
}

// tries is a sign-in through the provider, however it ends.
func (f *identityFixture) tries(t *testing.T, p *fakeProvider, subject string, claims map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	p.mu.Lock()
	p.claims = func(c map[string]any) {
		c["sub"] = hubtest.ID(subject).String()
		for k, v := range claims {
			if c[k] = v; v == nil {
				delete(c, k)
			}
		}
	}
	p.mu.Unlock()
	path, cookie := f.begin(t, p, "")
	return f.callback(path, cookie)
}

// stateOf is a node's state as an administrator sees it.
func (f *nodesFixture) stateOf(t *testing.T, id string) string {
	t.Helper()
	for _, n := range f.list(t, f.root, "?all=true") {
		if n.ID == id {
			return n.State
		}
	}
	return ""
}

func (f *nodesFixture) waitStateOf(t *testing.T, id, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got := f.stateOf(t, id)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("node is %q, never %q", got, want)
		}
	}
}

// refusedAttach checks that a credential does not attach and is told why.
func (f *nodesFixture) refusedAttach(t *testing.T, credential string) {
	t.Helper()
	conn, err := attach.Target{Origin: f.url, Token: credential}.Dial(t.Context())
	if err == nil {
		conn.Close()
		t.Fatal("a suspended node attached")
	}
	if !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "no longer admitted") {
		t.Fatal(err)
	}
}

var regularMethods = []string{useMethod, nodesMethod, updatesMethod, connectionListPath, "/cxz.SessionService/*", "/cxz.ProjectService/*", "/cxz.AccountService/*", "/cxz.SkillService/*", "/cxz.InstallationService/*"}

// Only these holders have a binding in this test directory.
func only(p *fakeProvider, names ...string) Identity {
	return Identity{TokenLogin: true, OIDC: p.config(), Roster: &Roster{Tenant: strings.Join(names, " ")}}
}

func TestTakingSomebodyOffTheListSuspendsThem(t *testing.T) {
	compareOften(t)
	p := newFakeProvider(t)
	p.server.Start()
	dir := t.TempDir()

	first := skillsHub{startNodesHub(t, only(p, "alice", "bob"), dir)}
	alice, bob := first.person(t, p, "alice", "alice@example.com"), first.person(t, p, "bob", "bob@example.com")
	box, theirs := first.machine(t, alice, "box"), first.machine(t, bob, "box")
	waiting := first.create(t, alice, "waiting")
	stop := first.attach(t, box)
	first.waitState(t, alice, box.id, "attached")
	stop()
	first.put(t, alice, "review", "one", true)
	first.stop()
	kept := func(f skillsHub) (hubstore.Node, []hubstore.Skill) {
		t.Helper()
		s := f.auth(t)
		node, err := s.NodeByCredential(t.Context(), box.credential)
		if err != nil {
			t.Fatal("the credential is gone:", err)
		}
		if _, err = s.NodeByJoinToken(t.Context(), waiting.Token); err != nil {
			t.Fatal("the join token is gone:", err)
		}
		skills, err := s.Skills(t.Context(), node.Owner)
		if err != nil {
			t.Fatal(err)
		}
		return node, skills
	}

	logged := captureLogs(t)
	second := skillsHub{startNodesHub(t, only(p, "bob"), dir)}
	second.root = second.token(t)
	before, skills := kept(second)
	if len(skills) != 1 {
		t.Fatalf("%+v\n%s", skills, logged)
	}
	for id, want := range map[string]string{box.id: "suspended", waiting.ID: "suspended", theirs.id: "detached"} {
		if got := second.stateOf(t, id); got != want {
			t.Fatalf("%s is %q, want %q", id, got, want)
		}
	}
	for range failuresPerMinute + 1 { // it guesses at nothing, and is not made to wait
		second.refusedAttach(t, box.credential)
		if _, err := (attach.Target{Origin: second.url, Token: waiting.Token}).Join(t.Context()); err == nil || errors.Is(err, attach.ErrJoinRefused) || !strings.Contains(err.Error(), "no longer admitted") {
			t.Fatal("joining:", err)
		}
	}
	for _, line := range []string{"node " + box.id + ": refused to attach from", "node " + waiting.ID + ": refused to join from"} {
		if !strings.Contains(logged.String(), line) {
			t.Fatalf("not logged: %s\n%s", line, logged)
		}
	}
	refused(t, second.tries(t, p, "alice", map[string]any{"email": "alice@example.com"}), http.StatusForbidden, "This account may not sign in to this hub.")
	// A gateway that keeps trying gets nothing, and nobody else is concerned.
	stop = second.attach(t, box)
	second.attach(t, theirs)
	second.waitStateOf(t, theirs.id, "attached")
	stop()
	if after, still := kept(second); after != before || len(still) != 1 || still[0] != skills[0] {
		t.Fatalf("%+v, was %+v", after, before)
	}
	if n := box.skills.changes(); n != 0 {
		t.Fatal("skills were brought to a suspended node:", n)
	}
	second.stop()

	third := skillsHub{startNodesHub(t, only(p, "alice", "bob"), dir)}
	third.attach(t, box) // before anybody signed in
	alice = third.person(t, p, "alice", "alice@example.com")
	third.waitSkill(t, alice, "review", box, "synced")
	box.holds(t, map[string]string{"review": "one true"})
	if joined := third.join(t, waiting.Token); joined.ID != waiting.ID {
		t.Fatalf("%+v", joined)
	}
	if nodes := third.list(t, alice, ""); len(nodes) != 2 || nodes[0].ID != box.id || nodes[0].State != "attached" {
		t.Fatalf("%+v", nodes)
	}
}

// A change at roster reaches existing sessions without another login.
func TestRosterChangesEndExistingSessions(t *testing.T) {
	f := newNodesFixture(t)
	n := f.create(t, f.alice, "box")
	g := f.join(t, n.Token)
	f.gateway(t, "alice-box", g.Token)
	f.waitState(t, f.alice, n.ID, "attached")
	f.roster.Allow("alice")
	f.waitStateOf(t, n.ID, "suspended")
	f.refusedAttach(t, g.Token)
	if w := f.get("/auth/status", f.alice); w.Code != 401 {
		t.Fatal("still admitted", w.Code)
	}
	if w := f.get("/auth/status", f.bob); w.Code != 200 {
		t.Fatal(w.Code)
	}
	f.roster.Allow("alice", regularMethods...)
	f.waitStateOf(t, n.ID, "attached")
	if w := f.get("/auth/status", f.alice); w.Code != 401 {
		t.Fatal("old session revived")
	}
	f.roster.Invalidate("bob")
	for until := time.Now().Add(5 * time.Second); f.get("/auth/status", f.bob).Code != 401; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("invalidation did not reach the hub")
		}
	}
}

// Signing in with the token, and with a provider that is not there any more, is
// a matter of the configuration too.
func TestAWayInThatIsGoneSuspendsWhoCameByIt(t *testing.T) {
	p, other := newFakeProvider(t), newFakeProvider(t)
	p.server.Start()
	other.server.Start()
	dir := t.TempDir()
	f := startNodesHub(t, Identity{TokenLogin: true, OIDC: p.config()}, dir)
	alice, root := f.person(t, p, "alice", "alice@example.com"), f.token(t)
	hers, its := f.create(t, alice, "box"), f.create(t, root, "box")
	f.stop()
	for _, tc := range []struct {
		name      string
		identity  Identity
		hers, its bool
	}{
		{"nothing changed", Identity{TokenLogin: true, OIDC: p.config()}, false, false},
		{"no provider", Identity{TokenLogin: true}, true, false},
		{"another provider", Identity{TokenLogin: true, OIDC: other.config()}, false, false},
		{"no token", Identity{OIDC: p.config()}, false, true},
		{"as it was", Identity{TokenLogin: true, OIDC: p.config()}, false, false},
	} {
		f := startNodesHub(t, tc.identity, dir)
		for token, want := range map[string]bool{hers.Token: tc.hers, its.Token: tc.its} {
			node, err := f.auth(t).NodeByJoinToken(t.Context(), token)
			if err != nil {
				t.Fatal(tc.name, err)
			}
			if !want {
				continue // joining would use the token up
			}
			if _, err = (attach.Target{Origin: f.url, Token: token}).Join(t.Context()); err == nil || !strings.Contains(err.Error(), "no longer admitted") {
				t.Fatalf("%s: %s: %v", tc.name, node.ID, err)
			}
		}
		f.stop()
	}
	last := startNodesHub(t, Identity{TokenLogin: true, OIDC: p.config()}, dir)
	last.join(t, hers.Token)
	last.join(t, its.Token)
}

func TestAnAdministratorRemovesASuspendedNode(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	dir := t.TempDir()
	f := startNodesHub(t, only(p, "alice"), dir)
	node := f.create(t, f.person(t, p, "alice", "alice@example.com"), "box")
	credential := f.join(t, node.Token).Token
	f.stop()
	f = startNodesHub(t, only(p, "bob"), dir)
	f.root = f.token(t)
	f.refusedAttach(t, credential)
	if w := f.ask(http.MethodDelete, "/hub/nodes/"+node.ID, "", f.root); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	if _, err := (attach.Target{Origin: f.url, Token: credential}).Dial(t.Context()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
}

// A node that is being brought a skill when its owner is suspended is brought no
// more of them.
func TestSuspendingSomebodyStopsTheirSkills(t *testing.T) {
	compareOften(t)
	p := newFakeProvider(t)
	p.server.Start()
	f := skillsHub{startNodesHub(t, only(p, "alice"), t.TempDir())}
	alice := f.person(t, p, "alice", "alice@example.com")
	f.root = f.token(t)
	box := f.machine(t, alice, "box")
	entered := make(chan struct{}, 1)
	ended := make(chan struct{}, 1)
	box.skills.before = func(ctx context.Context, _ string) error {
		entered <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
		return ctx.Err()
	}
	for _, name := range []string{"one", "two", "three"} {
		f.put(t, alice, name, "text", true)
	}
	f.attach(t, box)
	<-entered
	f.roster.Allow("alice")
	f.waitStateOf(t, box.id, "suspended")
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the call under way went on")
	}
	select {
	case <-entered:
		t.Fatal("another was brought")
	case <-time.After(5 * mirrorInterval):
	}
	box.holds(t, map[string]string{})

	box.skills.set(func(s *nodeSkills) { s.before = nil })
	f.roster.Allow("alice", regularMethods...)
	f.waitStateOf(t, box.id, "attached")
	alice = f.person(t, p, "alice", "alice@example.com")
	// The gateway never stopped asking.
	f.waitState(t, alice, box.id, "attached")
	f.waitSkill(t, alice, "three", box, "synced")
	want := map[string]string{"one": "text true", "two": "text true", "three": "text true"}
	for deadline := time.Now().Add(5 * time.Second); !maps.Equal(box.skills.has(t), want); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(box.skills.has(t))
		}
	}
}

// People come and go while their gateways attach, join and are looked at.
// Whatever was let in just before the last refusal does not outlive it.
func TestNothingSlipsPastASuspension(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	identity := Identity{TokenLogin: true, OIDC: p.config()}

	f := startNodesHub(t, identity, t.TempDir())
	f.root = f.token(t)
	alice := f.person(t, p, "alice", "alice@example.com")
	node, spare := f.create(t, alice, "box"), f.create(t, alice, "spare")
	credential := f.join(t, node.Token).Token

	var mu sync.Mutex
	var conns []net.Conn
	stop := make(chan struct{})
	var wg sync.WaitGroup
	loop := func(do func()) {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					do()
				}
			}
		})
	}
	for range 4 {
		loop(func() {
			conn, err := attach.Target{Origin: f.url, Token: credential}.Dial(t.Context())
			if err != nil {
				if !strings.Contains(err.Error(), "403") {
					t.Error(err)
				}
				return
			}
			mu.Lock()
			defer mu.Unlock()
			conns = append(conns, conn)
		})
	}
	loop(func() { f.list(t, f.root, "?all=true") })
	loop(func() {
		w := f.ask(http.MethodPost, "/auth/login", `{"token":"`+identityToken+`"}`, "")
		f.ask(http.MethodPost, "/auth/logout", "", setCookie(w, cookieName).Value)
	})
	var sessions []string
	for i := range 6 {
		if i > 0 {
			f.roster.Allow("alice", regularMethods...)
			f.waitStateOf(t, spare.ID, "pending")
		}
		w := f.tries(t, p, "alice", map[string]any{"email": "alice@example.com"})
		if w.Code != http.StatusSeeOther {
			t.Fatal(w.Code, w.Body)
		}
		sessions = append(sessions, setCookie(w, cookieName).Value)
		if i%2 == 0 {
			time.Sleep(3 * time.Millisecond)
		}
		f.roster.Allow("alice")
		f.waitStateOf(t, node.ID, "suspended")
		if w = f.tries(t, p, "alice", map[string]any{}); w.Code != http.StatusForbidden {
			t.Fatal(w.Code, w.Body)
		}
	}
	close(stop)
	wg.Wait()

	if got := f.stateOf(t, node.ID); got != "suspended" {
		t.Fatal(got)
	}
	for _, session := range sessions {
		if w := f.get("/auth/status", session); w.Code != http.StatusUnauthorized {
			t.Fatal("a session outlived the refusal:", w.Code)
		}
	}
	if len(conns) == 0 {
		t.Fatal("nothing ever attached, so nothing was tried")
	}
	for _, conn := range conns {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, err := io.Copy(io.Discard, conn)
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			t.Fatal("an attachment outlived the refusal")
		}
		conn.Close()
	}
	if stored, err := f.auth(t).NodeByCredential(t.Context(), credential); err != nil || stored.ID != uuid.MustParse(node.ID) {
		t.Fatal(stored, err)
	}
	if _, err := f.auth(t).NodeByJoinToken(t.Context(), spare.Token); err != nil {
		t.Fatal(err)
	}
}

// Somebody the hub does not know stays unknown, and changes nothing for the
// people it does.
func TestARefusedStrangerSuspendsNobody(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := startNodesHub(t, only(p, "alice"), t.TempDir())
	alice := f.person(t, p, "alice", "alice@example.com")
	if w := f.tries(t, p, "eve", map[string]any{"email": "eve@example.com"}); w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
	// Nor does an answer that is not verified to be about anybody.
	if w := f.tries(t, p, "alice", map[string]any{"email": "alice@left.example", "aud": "other"}); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	status := f.get("/auth/status", alice)
	var who struct{ Email string }
	if err := json.Unmarshal(status.Body.Bytes(), &who); err != nil || status.Code != http.StatusOK || who.Email != "alice@example.com" {
		t.Fatal(status.Code, status.Body)
	}
	if users, err := f.auth(t).Users(t.Context()); err != nil || len(users) != 1 || users[0].Email != "alice@example.com" {
		t.Fatalf("%+v %v", users, err)
	}
}
