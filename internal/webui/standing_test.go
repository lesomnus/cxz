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
		c["sub"] = subject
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

func only(p *fakeProvider, emails ...string) Identity {
	c := p.config()
	c.AllowedEmails = emails
	return Identity{TokenLogin: true, OIDC: c}
}

// Somebody is taken off the list and the hub is started again. Everything of
// theirs waits, and goes on when they are back on it without anything having to
// be done again.
func TestTakingSomebodyOffTheListSuspendsThem(t *testing.T) {
	compareOften(t)
	p := newFakeProvider(t)
	p.server.Start()
	dir := t.TempDir()

	first := skillsHub{startNodesHub(t, only(p, "alice@example.com", "bob@example.com"), dir)}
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
	second := skillsHub{startNodesHub(t, only(p, "bob@example.com"), dir)}
	second.root = second.token(t)
	before, skills := kept(second)
	if len(skills) != 1 || !strings.Contains(logged.String(), "user "+before.Owner.String()+" is suspended with 2 nodes: not in allowed_emails or allowed_domains") {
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

	third := skillsHub{startNodesHub(t, only(p, "alice@example.com", "bob@example.com"), dir)}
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

// The configuration is the same and the provider says something else. That is
// heard when they try to sign in, and holds after a restart.
func TestARefusedSignInSuspendsWhoseItIs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		claims map[string]any
		accept bool // accept_unverified_email from the restart on
		after  string
	}{
		{"another address", map[string]any{"email": "alice@left.example"}, false, "suspended"},
		{"no address", map[string]any{"email": nil}, false, "suspended"},
		{"unverified", map[string]any{"email_verified": false}, true, "suspended"},
		{"unstated", map[string]any{"email_verified": nil}, false, "suspended"},
		{"unstated, accepted later", map[string]any{"email_verified": nil}, true, "detached"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFakeProvider(t)
			p.server.Start()
			dir := t.TempDir()
			identity := Identity{TokenLogin: true, OIDC: p.config()}
			identity.OIDC.AllowedDomains = []string{"example.com"}
			f := startNodesHub(t, identity, dir)
			f.alice, f.bob, f.root = f.person(t, p, "alice", "alice@example.com"), f.person(t, p, "bob", "bob@example.com"), f.token(t)
			elsewhere := f.person(t, p, "alice", "alice@example.com")
			node := f.create(t, f.alice, "box")
			credential := f.join(t, node.Token).Token
			f.gateway(t, "box", credential)
			f.waitState(t, f.alice, node.ID, "attached")
			f.openStream(t, node.ID)

			if w := f.tries(t, p, "alice", tc.claims); w.Code != http.StatusForbidden {
				t.Fatal(w.Code, w.Body)
			}
			// All of it is over by the time the refusal is answered.
			if got := f.stateOf(t, node.ID); got != "suspended" {
				t.Fatal(got)
			}
			for who, session := range map[string]string{"": f.alice, "elsewhere": elsewhere} {
				for _, path := range []string{"/auth/status", "/hub/nodes", "/hub/skills"} {
					if w := f.get(path, session); w.Code != http.StatusUnauthorized {
						t.Fatalf("a session %s goes on: %s: %d", who, path, w.Code)
					}
				}
			}
			f.waitStreamEnd(t)
			f.refusedAttach(t, credential)
			if w := f.get("/auth/status", f.bob); w.Code != http.StatusOK {
				t.Fatal("somebody else was signed out:", w.Code)
			}
			for _, n := range f.list(t, f.root, "?all=true") {
				if n.Owner.Email == "" && n.Owner.Name != "Alice" {
					t.Fatalf("nobody can tell whose it is: %+v", n.Owner)
				}
			}

			f.stop()
			identity.OIDC.AcceptUnverifiedEmail = tc.accept
			again := startNodesHub(t, identity, dir)
			again.root = again.token(t)
			if got := again.stateOf(t, node.ID); got != tc.after {
				t.Fatalf("started again it is %q, want %q", got, tc.after)
			}
			again.alice = again.person(t, p, "alice", "alice@example.com")
			again.gateway(t, "box", credential)
			again.waitState(t, again.alice, node.ID, "attached")
			if w := again.rpc("@box", again.alice); w.Code != http.StatusOK {
				t.Fatal(w.Code, w.Body)
			}
		})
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
		{"another provider", Identity{TokenLogin: true, OIDC: other.config()}, true, false},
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

func TestWhoIsRefused(t *testing.T) {
	const issuer = "https://idp.example"
	config := func(change func(*Identity)) *members {
		v := Identity{TokenLogin: true, OIDC: &OIDC{Issuer: issuer, AllowedEmails: []string{"Bob@other.example"}, AllowedDomains: []string{"example.com"}}}
		if change != nil {
			change(&v)
		}
		m := &members{config: v}
		if v.OIDC != nil {
			m.oidc = &oidcLogin{config: *v.OIDC}
		}
		return m
	}
	alice := hubstore.User{Issuer: issuer, Subject: "1", Email: "alice@example.com", EmailVerified: hubstore.EmailVerified}
	with := func(change func(*hubstore.User)) hubstore.User { u := alice; change(&u); return u }
	for _, tc := range []struct {
		name    string
		m       *members
		u       hubstore.User
		refused bool
	}{
		{"allowed domain", config(nil), alice, false},
		{"allowed email in another case", config(nil), with(func(u *hubstore.User) { u.Email = "bob@OTHER.example" }), false},
		{"neither", config(nil), with(func(u *hubstore.User) { u.Email = "eve@other.example" }), true},
		{"no email", config(nil), with(func(u *hubstore.User) { u.Email = "" }), true},
		{"everybody is allowed", config(func(v *Identity) { v.OIDC.AllowedDomains, v.OIDC.AllowedEmails = nil, nil }), with(func(u *hubstore.User) { u.Email = "eve@other.example" }), false},
		{"unverified", config(func(v *Identity) { v.OIDC.AcceptUnverifiedEmail = true }), with(func(u *hubstore.User) { u.EmailVerified = hubstore.EmailUnverified }), true},
		{"unstated", config(nil), with(func(u *hubstore.User) { u.EmailVerified = hubstore.EmailUnstated }), true},
		{"unstated and accepted", config(func(v *Identity) { v.OIDC.AcceptUnverifiedEmail = true }), with(func(u *hubstore.User) { u.EmailVerified = hubstore.EmailUnstated }), false},
		{"from before it was kept", config(nil), with(func(u *hubstore.User) { u.EmailVerified = "" }), false},
		{"from before, and not allowed", config(nil), with(func(u *hubstore.User) { u.EmailVerified, u.Email = "", "eve@other.example" }), true},
		{"another issuer", config(nil), with(func(u *hubstore.User) { u.Issuer = "https://other.example" }), true},
		{"Google without a scheme", config(func(v *Identity) { v.OIDC.Issuer = "https://accounts.google.com" }), with(func(u *hubstore.User) { u.Issuer = "accounts.google.com" }), false},
		{"another without a scheme", config(nil), with(func(u *hubstore.User) { u.Issuer = "idp.example" }), true},
		{"no provider", config(func(v *Identity) { v.OIDC = nil }), alice, true},
		{"token", config(nil), hubstore.User{Issuer: hubstore.TokenIssuer, Subject: hubstore.TokenSubject}, false},
		{"token that is off", config(func(v *Identity) { v.TokenLogin = false }), hubstore.User{Issuer: hubstore.TokenIssuer, Subject: hubstore.TokenSubject}, true},
	} {
		if why := tc.m.refuses(tc.u); (why != "") != tc.refused {
			t.Errorf("%s: %q", tc.name, why)
		}
	}
}

func TestAnAdministratorRemovesASuspendedNode(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	dir := t.TempDir()
	f := startNodesHub(t, only(p, "alice@example.com"), dir)
	node := f.create(t, f.person(t, p, "alice", "alice@example.com"), "box")
	credential := f.join(t, node.Token).Token
	f.stop()
	f = startNodesHub(t, only(p, "bob@example.com"), dir)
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
	f := skillsHub{startNodesHub(t, only(p, "alice@example.com"), t.TempDir())}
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
	f.tries(t, p, "alice", map[string]any{"email": "alice@left.example"})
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
	identity.OIDC.AllowedDomains = []string{"example.com"}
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
		w := f.tries(t, p, "alice", map[string]any{"email": "alice@example.com"})
		if w.Code != http.StatusSeeOther {
			t.Fatal(w.Code, w.Body)
		}
		sessions = append(sessions, setCookie(w, cookieName).Value)
		if i%2 == 0 {
			time.Sleep(3 * time.Millisecond)
		}
		if w = f.tries(t, p, "alice", map[string]any{"email": "alice@left.example"}); w.Code != http.StatusForbidden {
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
	f := startNodesHub(t, only(p, "alice@example.com"), t.TempDir())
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
