package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
)

// nodeAccounts is a node's AccountService: the Manager's own, over a database of
// its own, with only the logins made up. Erasing takes sessions with it, so the
// hub asking for that fails the test whatever the test is about.
type nodeAccounts struct {
	resource.AccountServiceServer
	t  *testing.T
	mu sync.Mutex
	// before and listing are asked first, by what changes something and by what
	// lists; after is what a change answers with once it is done.
	before  func(ctx context.Context, method string) error
	listing func(ctx context.Context) error
	// asking is asked before a login is told of, which mute refuses to.
	asking func(ctx context.Context)
	mute   bool
	after  func(method string) error
	// old is a Manager from before profile keys.
	old    bool
	wrote  []string
	logins map[string]string // by profile key
}

// accountRuntime is the part of a Manager under its AccountService.
type accountRuntime struct {
	api.UnimplementedSessionsServer
	assets.Uploader
	of *nodeAccounts
}

func (accountRuntime) CheckContainer(context.Context, *api.ProjectRequest) error {
	return nil
}

func (accountRuntime) RegisterProject(context.Context, string, string) (*api.Project, error) {
	return nil, status.Error(codes.Unimplemented, "no projects")
}
func (accountRuntime) ResourceSnapshot(context.Context) (*api.ProjectList, *api.SessionList, error) {
	return &api.ProjectList{}, &api.SessionList{}, nil
}
func (accountRuntime) SetSessionTitle(context.Context, string, string) (string, error) {
	return "", status.Error(codes.Unimplemented, "no sessions")
}
func (r accountRuntime) AccountStatus(_ context.Context, key, _, backend string) (accounts.AuthStatus, error) {
	if backend == accounts.ProjectLocalOAuth {
		return accounts.AuthStatus{State: "session_scoped"}, nil
	}
	r.of.mu.Lock()
	defer r.of.mu.Unlock()
	state := r.of.logins[key]
	if state == "" {
		state = "login_required"
	}
	return accounts.AuthStatus{State: state}, nil
}
func (r accountRuntime) LogoutAccount(context.Context, string, string, string) error {
	r.of.t.Error("the hub logged an account out")
	return nil
}

func newNodeAccounts(t *testing.T) *nodeAccounts {
	t.Helper()
	s := &nodeAccounts{t: t, logins: map[string]string{}}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stack, err := lifecycle.Build(t.Context(), db, accountRuntime{of: s}, nil, lifecycle.Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	s.AccountServiceServer = stack.Account()
	return s
}

func (s *nodeAccounts) set(change func(*nodeAccounts)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func (s *nodeAccounts) told(v *resource.Account) *resource.Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v != nil && s.old {
		v = proto.CloneOf(v)
		v.SetProfileKey("")
	}
	return v
}

func (s *nodeAccounts) change(ctx context.Context, method string, do func() (*resource.Account, error)) (*resource.Account, error) {
	s.mu.Lock()
	before, after := s.before, s.after
	s.mu.Unlock()
	if before != nil {
		if err := before(ctx, method); err != nil {
			return nil, err
		}
	}
	v, err := do()
	if err == nil {
		s.set(func(s *nodeAccounts) { s.wrote = append(s.wrote, method) })
		if after != nil {
			err = after(method)
		}
	}
	return s.told(v), err
}

func (s *nodeAccounts) List(ctx context.Context, r *resource.AccountListRequest) (*resource.AccountListResponse, error) {
	s.mu.Lock()
	listing := s.listing
	s.mu.Unlock()
	if listing != nil {
		if err := listing(ctx); err != nil {
			return nil, err
		}
	}
	res, err := s.AccountServiceServer.List(ctx, r)
	if err == nil {
		items := res.GetItems()
		for i := range items {
			items[i] = s.told(items[i])
		}
		res.SetItems(items)
	}
	return res, err
}

func (s *nodeAccounts) Add(ctx context.Context, r *resource.AccountAddRequest) (*resource.Account, error) {
	s.mu.Lock()
	if s.old {
		r = proto.CloneOf(r)
		r.ClearProfileKey()
	}
	s.mu.Unlock()
	return s.change(ctx, "add "+r.GetAlias(), func() (*resource.Account, error) { return s.AccountServiceServer.Add(ctx, r) })
}

func (s *nodeAccounts) Patch(ctx context.Context, r *resource.AccountPatchRequest) (*resource.Account, error) {
	return s.change(ctx, "patch", func() (*resource.Account, error) { return s.AccountServiceServer.Patch(ctx, r) })
}

func (s *nodeAccounts) Status(ctx context.Context, r *resource.AccountRef) (*resource.AccountAuthStatus, error) {
	s.mu.Lock()
	asking, mute := s.asking, s.mute
	s.mu.Unlock()
	if asking != nil {
		asking(ctx)
	}
	if mute {
		return nil, status.Error(codes.Unimplemented, "no logins")
	}
	return s.AccountServiceServer.Status(ctx, r)
}

func (s *nodeAccounts) Erase(context.Context, *resource.AccountRef) (*resource.AccountEraseResponse, error) {
	s.t.Error("the hub erased an account, and with it every session of it")
	return nil, status.Error(codes.PermissionDenied, "never")
}

func (s *nodeAccounts) Logout(context.Context, *resource.AccountRef) (*resource.AccountAuthStatus, error) {
	s.t.Error("the hub logged an account out")
	return nil, status.Error(codes.PermissionDenied, "never")
}

func (s *nodeAccounts) LoginInfo(context.Context, *resource.AccountRef) (*resource.AccountLoginInfo, error) {
	s.t.Error("the hub asked how to log in")
	return nil, status.Error(codes.PermissionDenied, "never")
}

func (s *nodeAccounts) all(t *testing.T) []*resource.Account {
	t.Helper()
	res, err := s.AccountServiceServer.List(context.WithoutCancel(t.Context()), resource.AccountListRequest_builder{Size: 200}.Build())
	if err != nil {
		t.Fatal(err)
	}
	return res.GetItems()
}

// has is what the node's accounts are called, and whether they are in use.
func (s *nodeAccounts) has(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, v := range s.all(t) {
		state := ""
		if v.GetRetired() {
			state = " (retired)"
		}
		if v.GetLoginIdentity() != "" {
			state += " " + v.GetLoginIdentity()
		}
		out[v.GetAlias()] = v.GetName() + state
	}
	return out
}

func (s *nodeAccounts) get(t *testing.T, alias string) *resource.Account {
	t.Helper()
	for _, v := range s.all(t) {
		if v.GetAlias() == alias {
			return v
		}
	}
	t.Fatalf("the node has no %s: %v", alias, s.has(t))
	return nil
}

// register is cxz account add on the node itself, and edit a change made there.
func (s *nodeAccounts) register(t *testing.T, agent, alias, name string) *resource.Account {
	t.Helper()
	v, err := s.AccountServiceServer.Add(t.Context(), resource.AccountAddRequest_builder{Alias: alias, Name: name, Agent: agent}.Build())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (s *nodeAccounts) edit(t *testing.T, alias string, change resource.AccountPatchRequest_builder) {
	t.Helper()
	// The hub may write at the same moment.
	for range 20 {
		v := s.get(t, alias)
		change.Ref, change.DateUpdated = resource.AccountRef_builder{Id: v.GetId()}.Build(), v.GetDateUpdated()
		_, err := s.AccountServiceServer.Patch(t.Context(), change.Build())
		if err == nil {
			return
		}
		if status.Code(err) != codes.FailedPrecondition {
			t.Fatal(err)
		}
	}
	t.Fatal("the account never stood still")
}

func (s *nodeAccounts) changes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.wrote)
}

// accountsHub is a hub whose nodes are compared often.
type accountsHub struct{ *nodesFixture }

func newAccountsHub(t *testing.T) accountsHub {
	t.Helper()
	compareOften(t)
	return accountsHub{newNodesFixture(t)}
}

type accountMachine struct {
	id, credential string
	accounts       *nodeAccounts
	skills         *nodeSkills
	rpc            http.Handler
}

func (f accountsHub) machine(t *testing.T, session, name string) *accountMachine {
	t.Helper()
	node := f.create(t, session, name)
	m := &accountMachine{id: node.ID, credential: f.join(t, node.Token).Token, accounts: newNodeAccounts(t), skills: newNodeSkills(t)}
	g := grpc.NewServer()
	resource.RegisterAccountServiceServer(g, m.accounts)
	resource.RegisterSkillServiceServer(g, m.skills)
	m.rpc = testManagerRPC(t, g)
	return m
}

func (f accountsHub) attach(t *testing.T, m *accountMachine) (stop func()) {
	t.Helper()
	return attachGateway(t, f.url, m.id, m.credential, nil, m.rpc)
}

func (f accountsHub) add(t *testing.T, session, agent, alias, name string, backend ...string) (key string) {
	t.Helper()
	w := f.ask(http.MethodPost, accountsPath, fmt.Sprintf(`{"agent":%q,"alias":%q,"name":%q,"auth_backend":%q}`, agent, alias, name, strings.Join(backend, "")), session)
	var v struct{ Key string }
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusCreated || accounts.ValidateProfileKey(v.Key) != nil {
		t.Fatalf("add %s: %d %s", alias, w.Code, w.Body)
	}
	return v.Key
}

func (f accountsHub) do(t *testing.T, session, method, path, body string) {
	t.Helper()
	if w := f.ask(method, accountsPath+"/"+path, body, session); w.Code != http.StatusNoContent {
		t.Fatalf("%s %s %s: %d %s", method, path, body, w.Code, w.Body)
	}
}

func (f accountsHub) resolve(t *testing.T, key string, m *accountMachine, use string) {
	t.Helper()
	f.do(t, f.alice, http.MethodPost, key+"/resolve", `{"node":"`+m.id+`","use":"`+use+`"}`)
}

func (f accountsHub) exclude(t *testing.T, key string, m *accountMachine, excluded bool) {
	t.Helper()
	f.do(t, f.alice, http.MethodPost, key+"/exclude", fmt.Sprintf(`{"node":%q,"excluded":%v}`, m.id, excluded))
}

type accountList struct {
	Accounts []accountView
	Nodes    []accountHostView
}

func (f accountsHub) accounts(t *testing.T, session string) accountList {
	t.Helper()
	w := f.get(accountsPath, session)
	var v accountList
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

func (v accountList) account(key string) accountView {
	if i := slices.IndexFunc(v.Accounts, func(a accountView) bool { return a.Key == key }); i >= 0 {
		return v.Accounts[i]
	}
	return accountView{}
}

func (v accountList) at(key string, m *accountMachine) accountNodeView {
	for _, n := range v.account(key).Nodes {
		if n.Node.String() == m.id {
			return n
		}
	}
	return accountNodeView{}
}

func (v accountList) host(m *accountMachine) accountHostView {
	for _, n := range v.Nodes {
		if n.ID.String() == m.id {
			return n
		}
	}
	return accountHostView{}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never: " + what)
		}
	}
}

func (f accountsHub) wait(t *testing.T, session, key string, m *accountMachine, want string) (got accountNodeView) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		v := f.accounts(t, session)
		if got = v.at(key, m); got.Status == want {
			return got
		} else if time.Now().After(deadline) {
			t.Fatalf("never became %q: %+v", want, v)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (m *accountMachine) holds(t *testing.T, want map[string]string) {
	t.Helper()
	if got := m.accounts.has(t); !maps.Equal(got, want) {
		t.Fatalf("holds %v, want %v", got, want)
	}
}

func TestAnAccountIsTheSameOneOnEveryNodeOfItsOwner(t *testing.T) {
	f := newAccountsHub(t)
	box, laptop, theirs := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop"), f.machine(t, f.bob, "box")
	// The alias alone would make two accounts of it: here it was used before.
	box.accounts.register(t, "claude", "work", "Old")
	box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{Alias: proto.String("former")})
	work := f.add(t, f.alice, "claude", "work", "Work")
	f.wait(t, f.alice, work, box, "detached")

	f.attach(t, box)
	f.attach(t, theirs)
	f.wait(t, f.alice, work, box, "synced")
	play := f.add(t, f.alice, "codex", "play", "")
	f.wait(t, f.alice, play, box, "synced")
	f.do(t, f.alice, http.MethodPatch, play, `{"alias":"fun","description":"for fun"}`)
	f.wait(t, f.alice, play, box, "synced")
	eventually(t, "the rename", func() bool { return box.accounts.has(t)["fun"] == "play" })
	box.holds(t, map[string]string{"former": "Old", "work": "Work", "fun": "play"})

	// One that comes later has all of it at once, and the same accounts.
	f.wait(t, f.alice, play, laptop, "detached")
	f.attach(t, laptop)
	f.wait(t, f.alice, work, laptop, "synced")
	f.wait(t, f.alice, play, laptop, "synced")
	laptop.holds(t, map[string]string{"work": "Work", "fun": "play"})
	for _, alias := range []string{"work", "fun"} {
		here, there := box.accounts.get(t, alias), laptop.accounts.get(t, alias)
		if !bytes.Equal(here.GetId(), there.GetId()) || here.GetProfileKey() != there.GetProfileKey() || here.GetDesc() != there.GetDesc() {
			t.Fatalf("%s: %v %v", alias, here, there)
		}
	}

	// Nothing more is asked of a node that has it all.
	before := box.accounts.changes()
	time.Sleep(5 * mirrorInterval)
	if after := box.accounts.changes(); len(after) != len(before) {
		t.Fatal("keeps writing:", after)
	}
	f.waitState(t, f.bob, theirs.id, "attached")
	theirs.holds(t, map[string]string{})
	if v := f.accounts(t, f.bob); len(v.Accounts) != 0 || len(v.Nodes) != 1 {
		t.Fatalf("%+v", v)
	}
	if v := f.accounts(t, f.alice).host(box); len(v.Local) != 1 || v.Local[0].Alias != "former" {
		t.Fatalf("%+v", v)
	}
}

func TestHowANodeStandsWithALoginIsTold(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	codex, claude := f.add(t, f.alice, "codex", "codex", ""), f.add(t, f.alice, "claude", "claude", "", accounts.ProjectLocalOAuth)
	login := func(key, want string) {
		t.Helper()
		eventually(t, key+" "+want, func() bool { return f.accounts(t, f.alice).at(key, box).Login == want })
	}
	login(codex, "login_required")
	login(claude, "session_scoped")
	box.accounts.set(func(s *nodeAccounts) { s.logins[codex] = "ready" })
	login(codex, "ready")
	f.do(t, f.alice, http.MethodDelete, codex, "")
	f.wait(t, f.alice, codex, box, "retired")
	login(codex, "")
	if n := len(box.accounts.changes()); n != 3 {
		t.Fatal("asking changed something:", box.accounts.changes())
	}
}

// Whoever is told that an account is in use at a node is told how its login
// stands as well. Without that there is nothing to look again for soon.
func TestAnAccountIsNotSettledBeforeItsLoginIsKnown(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	asked, answer := make(chan struct{}, 100), make(chan struct{})
	box.accounts.set(func(s *nodeAccounts) {
		s.asking = func(ctx context.Context) {
			asked <- struct{}{}
			select {
			case <-answer:
			case <-ctx.Done():
			}
		}
	})
	stop := f.attach(t, box)
	key := f.add(t, f.alice, "claude", "work", "")
	waits := func(when string) {
		t.Helper()
		<-asked
		if got := f.accounts(t, f.alice).at(key, box); got.Status != "pending" || got.Login != "" {
			t.Fatalf("%s: %+v", when, got)
		}
		answer <- struct{}{}
		if got := f.wait(t, f.alice, key, box, "synced"); got.Login != "login_required" {
			t.Fatalf("%s: %+v", when, got)
		}
	}
	waits("added")
	f.do(t, f.alice, http.MethodDelete, key, "")
	for done := false; !done; {
		select {
		case <-asked:
			answer <- struct{}{}
		default:
			done = f.accounts(t, f.alice).at(key, box).Status == "retired"
		}
	}
	f.do(t, f.alice, http.MethodPost, key+"/restore", "")
	waits("restored")

	// A node that attaches anew is asked anew.
	for done := false; !done; {
		select {
		case <-asked:
			answer <- struct{}{}
		default:
			stop()
			done = true
		}
	}
	f.waitState(t, f.alice, box.id, "detached")
	for len(asked) > 0 {
		<-asked
	}
	f.attach(t, box)
	waits("attached again")

	// One that cannot say does not keep the account from being settled.
	box.accounts.set(func(s *nodeAccounts) { s.asking, s.mute = nil, true })
	close(answer)
	eventually(t, "no login is told", func() bool {
		got := f.accounts(t, f.alice).at(key, box)
		return got.Status == "synced" && got.Login == ""
	})
}

// A login binds the account to a provider account. The hub learns which from the
// first node that has one, so the first login on the others is held to it.
func TestAPinReachesEveryNodeAndIsTakenBackAtTheHub(t *testing.T) {
	f := newAccountsHub(t)
	box, laptop, late := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop"), f.machine(t, f.alice, "late")
	f.attach(t, box)
	f.attach(t, laptop)
	key := f.add(t, f.alice, "claude", "work", "Work")
	f.wait(t, f.alice, key, box, "synced")
	f.wait(t, f.alice, key, laptop, "synced")
	pin := func(m *accountMachine, to string) {
		t.Helper()
		m.accounts.edit(t, "work", resource.AccountPatchRequest_builder{LoginIdentity: &to})
	}
	is := func(m *accountMachine, want string) {
		t.Helper()
		eventually(t, "pin "+want, func() bool {
			return m.accounts.has(t)["work"] == strings.TrimSpace("Work "+want) && f.accounts(t, f.alice).at(key, m).Status == "synced"
		})
	}
	pin(box, "one")
	is(laptop, "one")
	is(box, "one")
	if w := f.get(accountsPath, f.alice); !strings.Contains(w.Body.String(), `"pinned":true`) || strings.Contains(w.Body.String(), `"one"`) {
		t.Fatal(w.Body)
	}
	f.attach(t, late)
	is(late, "one")

	// Another provider account there, however it came to be, is no small matter.
	pin(laptop, "two")
	if got := f.wait(t, f.alice, key, laptop, "conflict"); got.Reason != "changed" || !got.Held.Pinned {
		t.Fatalf("%+v", got)
	}
	is(box, "one")
	f.resolve(t, key, laptop, "hub")
	is(laptop, "one")

	f.do(t, f.alice, http.MethodPatch, key, `{"unpin":true}`)
	for _, m := range []*accountMachine{box, laptop, late} {
		is(m, "")
	}
	pin(laptop, "two")
	is(box, "two")
	is(late, "two")
}

func TestAnAccountChangedOnANodeIsNotReplaced(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	key := f.add(t, f.alice, "claude", "work", "Work")
	f.wait(t, f.alice, key, box, "synced")
	rename := func(alias, to string) {
		t.Helper()
		box.accounts.edit(t, alias, resource.AccountPatchRequest_builder{Name: &to})
	}
	rename("work", "Mine")
	got := f.wait(t, f.alice, key, box, "conflict")
	if got.Reason != "changed" || got.Held == nil || got.Held.Name != "Mine" {
		t.Fatalf("%+v", got)
	}
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Work 2"}`)
	time.Sleep(3 * mirrorInterval)
	f.wait(t, f.alice, key, box, "conflict")
	box.holds(t, map[string]string{"work": "Mine"})

	// Kept, it is left alone whatever either side does, until taken back.
	f.resolve(t, key, box, "node")
	f.wait(t, f.alice, key, box, "kept")
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Work 3"}`)
	rename("work", "Mine 2")
	time.Sleep(3 * mirrorInterval)
	f.wait(t, f.alice, key, box, "kept")
	box.holds(t, map[string]string{"work": "Mine 2"})
	f.resolve(t, key, box, "hub")
	f.wait(t, f.alice, key, box, "synced")
	box.holds(t, map[string]string{"work": "Work 3"})
	if w := f.ask(http.MethodPost, accountsPath+"/"+key+"/resolve", `{"node":"`+box.id+`","use":"hub"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}

	// The same change on both sides is no conflict.
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Both"}`)
	f.wait(t, f.alice, key, box, "synced")
	rename("work", "Agreed")
	f.wait(t, f.alice, key, box, "conflict")
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Agreed"}`)
	f.wait(t, f.alice, key, box, "synced")
}

func TestAnAliasOfTheNodesOwnIsNotTaken(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	mine := box.accounts.register(t, "claude", "work", "Mine")
	f.attach(t, box)
	key := f.add(t, f.alice, "claude", "work", "Work")
	if got := f.wait(t, f.alice, key, box, "conflict"); got.Reason != "alias" || got.Held != nil {
		t.Fatalf("%+v", got)
	}
	// There is nothing the hub's version could replace.
	if w := f.ask(http.MethodPost, accountsPath+"/"+key+"/resolve", `{"node":"`+box.id+`","use":"hub"}`, f.alice); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "alias") {
		t.Fatal(w.Code, w.Body)
	}
	time.Sleep(3 * mirrorInterval)
	box.holds(t, map[string]string{"work": "Mine"})
	if n := box.accounts.changes(); len(n) != 0 {
		t.Fatal(n)
	}
	// Not wanted there after all, it is not in the way, until it is.
	f.exclude(t, key, box, true)
	f.wait(t, f.alice, key, box, "excluded")
	f.exclude(t, key, box, false)
	f.wait(t, f.alice, key, box, "conflict")

	// Renaming either of them settles it. Here the node's own.
	box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{Alias: proto.String("mine")})
	f.wait(t, f.alice, key, box, "synced")
	box.holds(t, map[string]string{"work": "Work", "mine": "Mine"})
	if !bytes.Equal(box.accounts.get(t, "mine").GetId(), mine.GetId()) {
		t.Fatal("the node's own became another")
	}
	// The same for one that is there already, and is to be called that.
	f.do(t, f.alice, http.MethodPatch, key, `{"alias":"mine"}`)
	if got := f.wait(t, f.alice, key, box, "conflict"); got.Reason != "alias" {
		t.Fatalf("%+v", got)
	}
	f.do(t, f.alice, http.MethodPatch, key, `{"alias":"work"}`)
	f.wait(t, f.alice, key, box, "synced")
}

func TestARemovedAccountIsRetiredAndMayComeBack(t *testing.T) {
	f := newAccountsHub(t)
	box, laptop := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop")
	f.attach(t, box)
	stop := f.attach(t, laptop)
	keys := map[string]string{}
	for _, alias := range []string{"plain", "edited", "both", "gone"} {
		keys[alias] = f.add(t, f.alice, "claude", alias, "Hub")
		f.wait(t, f.alice, keys[alias], box, "synced")
		f.wait(t, f.alice, keys[alias], laptop, "synced")
	}
	id := box.accounts.get(t, "plain").GetId()
	stop()
	f.waitState(t, f.alice, laptop.id, "detached")
	for _, alias := range []string{"edited", "both"} {
		box.accounts.edit(t, alias, resource.AccountPatchRequest_builder{Name: proto.String("Mine")})
	}
	for _, key := range keys {
		f.do(t, f.alice, http.MethodDelete, key, "")
	}
	f.wait(t, f.alice, keys["plain"], box, "retired")
	f.wait(t, f.alice, keys["gone"], box, "retired")
	f.wait(t, f.alice, keys["edited"], box, "conflict")
	f.wait(t, f.alice, keys["both"], box, "conflict")
	box.holds(t, map[string]string{"plain": "Hub (retired)", "gone": "Hub (retired)", "edited": "Mine", "both": "Mine"})
	if w := f.ask(http.MethodDelete, accountsPath+"/"+keys["plain"], "", f.alice); w.Code != http.StatusNotFound {
		t.Fatal("removed twice:", w.Code)
	}
	// One that was away is told once it is back, and nobody new gets it.
	f.wait(t, f.alice, keys["plain"], laptop, "detached")
	laptop.holds(t, map[string]string{"plain": "Hub", "gone": "Hub", "edited": "Hub", "both": "Hub"})
	f.attach(t, laptop)
	f.wait(t, f.alice, keys["plain"], laptop, "retired")
	f.wait(t, f.alice, keys["edited"], laptop, "retired")
	late := f.machine(t, f.alice, "late")
	f.attach(t, late)
	eventually(t, "late is compared", func() bool { return f.accounts(t, f.alice).host(late).Attached })
	time.Sleep(3 * mirrorInterval)
	late.holds(t, map[string]string{})
	if got := f.accounts(t, f.alice).at(keys["plain"], late); got.Status != "" {
		t.Fatalf("%+v", got)
	}

	// Restored it is the same account, everywhere, also where it never was.
	f.do(t, f.alice, http.MethodPost, keys["plain"]+"/restore", "")
	for _, m := range []*accountMachine{box, laptop, late} {
		f.wait(t, f.alice, keys["plain"], m, "synced")
		if v := m.accounts.get(t, "plain"); v.GetRetired() || !bytes.Equal(v.GetId(), id) {
			t.Fatal(v)
		}
	}
	if w := f.ask(http.MethodPost, accountsPath+"/"+keys["plain"]+"/restore", "", f.alice); w.Code != http.StatusNotFound {
		t.Fatal("restored twice:", w.Code)
	}

	// Where it was edited, its owner decides: it is that node's, or retired too.
	f.resolve(t, keys["edited"], box, "node")
	eventually(t, "the node's own", func() bool {
		local := f.accounts(t, f.alice).host(box).Local
		return len(local) == 1 && local[0].Key == keys["edited"]
	})
	f.resolve(t, keys["both"], box, "hub")
	f.wait(t, f.alice, keys["both"], box, "retired")
	box.holds(t, map[string]string{"plain": "Hub", "gone": "Hub (retired)", "edited": "Mine", "both": "Hub (retired)"})
}

func TestTheAliasOfARemovedAccountIsFreedByRenamingIt(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	first := f.add(t, f.alice, "claude", "work", "First")
	f.wait(t, f.alice, first, box, "synced")
	f.do(t, f.alice, http.MethodDelete, first, "")
	if w := f.ask(http.MethodPost, accountsPath, `{"agent":"claude","alias":"work"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}
	f.do(t, f.alice, http.MethodPatch, first, `{"alias":"zz-before"}`)
	second := f.add(t, f.alice, "claude", "work", "Second")
	f.wait(t, f.alice, second, box, "synced")
	f.wait(t, f.alice, first, box, "retired")
	box.holds(t, map[string]string{"zz-before": "First (retired)", "work": "Second"})
}

// Aliases may move between the hub's own accounts while a node is away, so that
// one waits for the other there.
func TestAccountsThatPassOnAnAliasDoNotStandInEachOthersWay(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	stop := f.attach(t, box)
	var keys []string
	for _, alias := range []string{"a", "b", "c"} {
		keys = append(keys, f.add(t, f.alice, "claude", alias, strings.ToUpper(alias)))
		f.wait(t, f.alice, keys[len(keys)-1], box, "synced")
	}
	stop()
	f.waitState(t, f.alice, box.id, "detached")
	for i, alias := range []string{"z", "a", "b"} {
		f.do(t, f.alice, http.MethodPatch, keys[i], `{"alias":"`+alias+`"}`)
	}
	f.attach(t, box)
	for _, key := range keys {
		f.wait(t, f.alice, key, box, "synced")
	}
	box.holds(t, map[string]string{"z": "A", "a": "B", "b": "C"})
}

func TestAnAccountIsKeptOffANode(t *testing.T) {
	f := newAccountsHub(t)
	box, laptop, late := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop"), f.machine(t, f.alice, "late")
	stop := f.attach(t, box)
	f.attach(t, laptop)
	key := f.add(t, f.alice, "claude", "work", "Work")
	f.wait(t, f.alice, key, box, "synced")
	f.wait(t, f.alice, key, laptop, "synced")
	f.exclude(t, key, box, true)
	f.exclude(t, key, late, true)
	f.wait(t, f.alice, key, box, "excluded")
	box.holds(t, map[string]string{"work": "Work (retired)"})
	laptop.holds(t, map[string]string{"work": "Work"})

	// It is the hub that knows, so attaching anew does not undo it.
	stop()
	f.waitState(t, f.alice, box.id, "detached")
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Work 2"}`)
	f.attach(t, box)
	f.attach(t, late)
	eventually(t, "renamed all the same", func() bool { return box.accounts.has(t)["work"] == "Work 2 (retired)" })
	f.wait(t, f.alice, key, box, "excluded")
	f.wait(t, f.alice, key, late, "excluded")
	time.Sleep(3 * mirrorInterval)
	late.holds(t, map[string]string{})

	f.exclude(t, key, box, false)
	f.exclude(t, key, late, false)
	f.wait(t, f.alice, key, box, "synced")
	f.wait(t, f.alice, key, late, "synced")
	box.holds(t, map[string]string{"work": "Work 2"})
	late.holds(t, map[string]string{"work": "Work 2"})

	// Retired on the node itself is a change made there. Saying it here as well
	// settles that.
	box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{Retired: proto.Bool(true)})
	if got := f.wait(t, f.alice, key, box, "conflict"); got.Held == nil || !got.Held.Retired {
		t.Fatalf("%+v", got)
	}
	f.exclude(t, key, box, true)
	f.wait(t, f.alice, key, box, "excluded")
}

// How a Claude account logs in is each node's own choice, and no conflict.
func TestANodeChoosesHowAnAccountLogsIn(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	unasked := f.add(t, f.alice, "claude", "default", "")
	f.wait(t, f.alice, unasked, box, "synced")
	if v := box.accounts.get(t, "default"); v.GetAuthBackend() != accounts.BrokeredAccessToken {
		t.Fatal("not the default", v)
	}
	key := f.add(t, f.alice, "claude", "work", "Work", accounts.ProjectLocalOAuth)
	f.wait(t, f.alice, key, box, "synced")
	box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{AuthBackend: proto.String(accounts.BrokeredAccessToken)})
	time.Sleep(3 * mirrorInterval)
	f.wait(t, f.alice, key, box, "synced")
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Work 2"}`)
	eventually(t, "renamed", func() bool { return box.accounts.has(t)["work"] == "Work 2" })
	f.wait(t, f.alice, key, box, "synced")
	if v := box.accounts.get(t, "work"); v.GetAuthBackend() != accounts.BrokeredAccessToken {
		t.Fatal("the hub changed it", v)
	}
}

func TestAnAccountOfOneNodeIsAdopted(t *testing.T) {
	f := newAccountsHub(t)
	box, laptop := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop")
	before := box.accounts.register(t, "claude", "work", "Work")
	box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{Alias: proto.String("job"), LoginIdentity: proto.String("pin")})
	box.accounts.register(t, "codex", "spare", "Spare")
	box.accounts.edit(t, "spare", resource.AccountPatchRequest_builder{Retired: proto.Bool(true)})
	f.attach(t, box)
	f.attach(t, laptop)
	eventually(t, "told", func() bool { return len(f.accounts(t, f.alice).host(box).Local) == 2 })
	time.Sleep(3 * mirrorInterval)
	laptop.holds(t, map[string]string{})
	adopt := `{"node":"` + box.id + `"}`
	for _, tc := range []struct {
		key, session, body string
		code               int
	}{
		{"work", f.bob, adopt, 404},
		{"work", f.root, adopt, 404},
		{"job", f.alice, adopt, 404},
		{"work", f.alice, `{"node":"` + laptop.id + `"}`, 404},
		{"work", f.alice, adopt, 204},
		{"work", f.alice, adopt, 409},
		{"spare", f.alice, adopt, 204},
	} {
		if w := f.ask(http.MethodPost, accountsPath+"/"+tc.key+"/adopt", tc.body, tc.session); w.Code != tc.code {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
	f.wait(t, f.alice, "work", laptop, "synced")
	f.wait(t, f.alice, "work", box, "synced")
	// Retired there stays retired there, and is in use elsewhere.
	f.wait(t, f.alice, "spare", box, "excluded")
	f.wait(t, f.alice, "spare", laptop, "synced")
	laptop.holds(t, map[string]string{"job": "Work pin", "spare": "Spare"})
	if v := box.accounts.get(t, "job"); !bytes.Equal(v.GetId(), before.GetId()) || !bytes.Equal(v.GetId(), laptop.accounts.get(t, "job").GetId()) {
		t.Fatal("another account:", v)
	}
	if n := box.accounts.changes(); len(n) != 0 {
		t.Fatal("something was done to it:", n)
	}
	// It is the hub's now: what is changed here reaches it there.
	f.do(t, f.alice, http.MethodPatch, "work", `{"name":"Work 2"}`)
	eventually(t, "renamed", func() bool { return box.accounts.has(t)["job"] == "Work 2 pin" })
	f.do(t, f.alice, http.MethodDelete, "work", "")
	f.wait(t, f.alice, "work", box, "retired")

	away := f.machine(t, f.alice, "away")
	if w := f.ask(http.MethodPost, accountsPath+"/x/adopt", `{"node":"`+away.id+`"}`, f.alice); w.Code != http.StatusServiceUnavailable || w.Header().Get(connectionStateHeader) != connectionDetached {
		t.Fatal(w.Code, w.Header())
	}
}

// Two nodes that each registered an account under one alias have the same key for
// it without having been told. Adopting one meets the other.
func TestAdoptingMeetsTheSameKeyOnAnotherNode(t *testing.T) {
	f := newAccountsHub(t)
	box, same, other, kind := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "same"), f.machine(t, f.alice, "other"), f.machine(t, f.alice, "kind")
	box.accounts.register(t, "claude", "work", "Work")
	box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{LoginIdentity: proto.String("one")})
	same.accounts.register(t, "claude", "work", "Work")
	other.accounts.register(t, "claude", "work", "Work")
	other.accounts.edit(t, "work", resource.AccountPatchRequest_builder{LoginIdentity: proto.String("two")})
	kind.accounts.register(t, "codex", "work", "Work")
	for _, m := range []*accountMachine{box, same, other, kind} {
		f.attach(t, m)
	}
	eventually(t, "attached", func() bool { return len(f.accounts(t, f.alice).host(box).Local) == 1 })
	f.do(t, f.alice, http.MethodPost, "work/adopt", `{"node":"`+box.id+`"}`)
	f.wait(t, f.alice, "work", same, "synced")
	same.holds(t, map[string]string{"work": "Work one"})
	if got := f.wait(t, f.alice, "work", other, "conflict"); got.Reason != "changed" {
		t.Fatalf("%+v", got)
	}
	if got := f.wait(t, f.alice, "work", kind, "conflict"); got.Reason != "kind" || got.Held.Agent != "codex" {
		t.Fatalf("%+v", got)
	}
	if w := f.ask(http.MethodPost, accountsPath+"/work/resolve", `{"node":"`+kind.id+`","use":"hub"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}
	f.resolve(t, "work", kind, "node")
	f.wait(t, f.alice, "work", kind, "kept")
	other.holds(t, map[string]string{"work": "Work two"})
	kind.holds(t, map[string]string{"work": "Work"})
	// Removing it takes nothing out of use where it never was the hub's.
	f.do(t, f.alice, http.MethodDelete, "work", "")
	f.wait(t, f.alice, "work", box, "retired")
	f.wait(t, f.alice, "work", other, "")
	time.Sleep(3 * mirrorInterval)
	other.holds(t, map[string]string{"work": "Work two"})
	kind.holds(t, map[string]string{"work": "Work"})
	if v := f.accounts(t, f.alice); len(v.host(other).Local) != 1 || len(v.host(kind).Local) != 1 || len(v.host(box).Local) != 0 {
		t.Fatalf("%+v", v.Nodes)
	}
}

// An answer that is lost after the node did what it was asked must not make the
// hub's own account look like somebody's edit, whatever the hub has by then.
func TestALostAnswerAboutAnAccountIsNotAConflict(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	lost := make(chan string, 64)
	lose := func(method string) error {
		lost <- method
		return status.Error(codes.Unavailable, "lost")
	}
	box.accounts.after = lose
	f.attach(t, box)
	key := f.add(t, f.alice, "claude", "work", "One")
	<-lost
	box.accounts.set(func(s *nodeAccounts) { s.after = nil })
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Two"}`)
	f.wait(t, f.alice, key, box, "synced")
	box.holds(t, map[string]string{"work": "Two"})

	box.accounts.set(func(s *nodeAccounts) { s.after = lose })
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Three"}`)
	<-lost
	box.accounts.set(func(s *nodeAccounts) { s.after = nil })
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Four"}`)
	f.wait(t, f.alice, key, box, "synced")
	box.holds(t, map[string]string{"work": "Four"})

	box.accounts.set(func(s *nodeAccounts) { s.after = lose })
	f.do(t, f.alice, http.MethodDelete, key, "")
	<-lost
	box.accounts.set(func(s *nodeAccounts) { s.after = nil })
	f.do(t, f.alice, http.MethodPost, key+"/restore", "")
	f.wait(t, f.alice, key, box, "synced")
	box.holds(t, map[string]string{"work": "Four"})
}

// An edit on the node between listing and changing it is not written over.
func TestAnEditInTheMiddleOfAChangeIsNotLost(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	key := f.add(t, f.alice, "claude", "work", "One")
	f.wait(t, f.alice, key, box, "synced")
	var once sync.Once
	box.accounts.set(func(s *nodeAccounts) {
		s.before = func(context.Context, string) error {
			once.Do(func() { box.accounts.edit(t, "work", resource.AccountPatchRequest_builder{Name: proto.String("Mine")}) })
			return nil
		}
	})
	f.do(t, f.alice, http.MethodPatch, key, `{"name":"Two"}`)
	f.wait(t, f.alice, key, box, "conflict")
	box.holds(t, map[string]string{"work": "Mine"})
}

func TestANodeThatRefusesAnAccountGetsTheOthers(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	box.accounts.before = func(_ context.Context, method string) error {
		if method == "add bad" {
			return status.Error(codes.InvalidArgument, "not here")
		}
		return nil
	}
	bad, good := f.add(t, f.alice, "claude", "bad", ""), f.add(t, f.alice, "claude", "good", "")
	f.attach(t, box)
	f.wait(t, f.alice, good, box, "synced")
	if got := f.wait(t, f.alice, bad, box, "failed"); got.Error != "not here" {
		t.Fatalf("%+v", got)
	}
	// It is tried again when something changes, not all the time.
	var tries int
	box.accounts.set(func(s *nodeAccounts) {
		s.before = func(context.Context, string) error { s.set(func(*nodeAccounts) { tries++ }); return nil }
	})
	time.Sleep(5 * mirrorInterval)
	box.accounts.set(func(*nodeAccounts) {
		if tries != 0 {
			t.Error("tried again by itself:", tries)
		}
	})
	f.do(t, f.alice, http.MethodPatch, good, `{"name":"Good"}`)
	f.wait(t, f.alice, bad, box, "synced")
}

// What a Manager from before profile keys makes of an account could never be taken
// back, so none is made, be the node empty or not.
func TestANodeWithoutProfileKeysNeedsAnUpdate(t *testing.T) {
	f := newAccountsHub(t)
	empty, used := f.machine(t, f.alice, "empty"), f.machine(t, f.alice, "used")
	empty.accounts.old, used.accounts.old = true, true
	used.accounts.register(t, "claude", "mine", "Mine")
	key := f.add(t, f.alice, "claude", "work", "Work")
	(skillsHub{f.nodesFixture}).put(t, f.alice, "review", "one", true)
	for _, m := range []*accountMachine{empty, used} {
		f.attach(t, m)
		f.wait(t, f.alice, key, m, "needs_update")
		// It is no trouble to what else is brought there.
		eventually(t, "the skill", func() bool { return len(m.skills.has(t)) == 1 })
	}
	time.Sleep(3 * mirrorInterval)
	empty.holds(t, map[string]string{})
	used.holds(t, map[string]string{"mine": "Mine"})
	for _, m := range []*accountMachine{empty, used} {
		if n := m.accounts.changes(); len(n) != 0 {
			t.Fatal(n)
		}
		if v := f.accounts(t, f.alice).host(m); !v.Outdated || v.Error != "" || len(v.Local) != 0 {
			t.Fatalf("%+v", v)
		}
		if w := f.ask(http.MethodPost, accountsPath+"/mine/adopt", `{"node":"`+m.id+`"}`, f.alice); m == used && w.Code != http.StatusConflict {
			t.Fatal(w.Code, w.Body)
		}
	}
	// Its Manager may be updated without the gateway attaching again.
	for _, m := range []*accountMachine{empty, used} {
		m.accounts.set(func(s *nodeAccounts) { s.old = false })
		f.wait(t, f.alice, key, m, "synced")
	}

	// One without the service at all is the same.
	node := f.create(t, f.alice, "older")
	older := &accountMachine{id: node.ID, credential: f.join(t, node.Token).Token, rpc: testManagerRPC(t, oldManager())}
	f.attach(t, older)
	f.wait(t, f.alice, key, older, "needs_update")
}

// A gateway that goes away in the middle of a change picks up where it was.
func TestANodeMayLeaveWhileItIsBroughtAnAccount(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	entered := make(chan struct{}, 1)
	box.accounts.before = func(ctx context.Context, method string) error {
		if method != "add work" {
			return nil // It is asked first what it knows.
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	key := f.add(t, f.alice, "claude", "work", "Work")
	stop := f.attach(t, box)
	<-entered
	if got := f.accounts(t, f.alice).at(key, box); got.Status != "pending" {
		t.Fatalf("%+v", got)
	}
	stop()
	f.wait(t, f.alice, key, box, "detached")

	// Attached again before the hub noticed anything: the new one takes over.
	conn, err := (attach.Target{Origin: f.url, Token: box.credential}).Dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	box.accounts.set(func(s *nodeAccounts) { s.before = nil })
	f.attach(t, box)
	f.wait(t, f.alice, key, box, "synced")
	box.holds(t, map[string]string{"work": "Work"})
}

// Stopping the hub waits for its workers, and none starts after.
func TestTheHubStopsWhileItBringsAccounts(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	entered := make(chan struct{}, 1)
	box.accounts.listing = func(ctx context.Context) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	f.attach(t, box)
	<-entered
	stopped := make(chan struct{})
	go func() { f.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("waits for a node")
	}
}

// What the hub brings is never told as the node's own, whoever looks while
// accounts come, go and come back.
func TestAnAccountOfTheHubIsNeverToldAsANodesOwn(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			var v accountList
			if w := f.get(accountsPath, f.alice); json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Nodes) != 1 || len(v.Nodes[0].Local) != 0 {
				t.Errorf("%d %s", w.Code, w.Body)
				return
			}
		}
	})
	defer wg.Wait()
	defer close(done)
	for i := range 4 {
		key := f.add(t, f.alice, "claude", fmt.Sprintf("work-%d", i), "")
		f.wait(t, f.alice, key, box, "synced")
		f.do(t, f.alice, http.MethodDelete, key, "")
		f.wait(t, f.alice, key, box, "retired")
		f.do(t, f.alice, http.MethodPost, key+"/restore", "")
		f.wait(t, f.alice, key, box, "synced")
	}
}

// Usage of one account over several nodes is added up by this. The same key alone
// is not enough: two nodes that each registered "work" gave it one key.
func TestTheNodeListSaysWhichAccountsAreTheHubs(t *testing.T) {
	f := newAccountsHub(t)
	box, laptop, theirs := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop"), f.machine(t, f.bob, "box")
	for _, m := range []*accountMachine{box, laptop, theirs} {
		m.accounts.register(t, "claude", "work", "Work on "+m.id)
		m.accounts.register(t, "claude", "own", "Own")
	}
	said := func(body []byte) map[string][]string {
		t.Helper()
		var v struct{ Nodes []nodeView }
		if err := json.Unmarshal(body, &v); err != nil {
			t.Fatal(err, string(body))
		}
		out := map[string][]string{}
		for _, n := range v.Nodes {
			if n.KeptAccounts != nil {
				out[n.ID.String()] = *n.KeptAccounts
			}
		}
		return out
	}
	kept := func(want ...map[string][]string) {
		t.Helper()
		var got map[string][]string
		eventually(t, fmt.Sprint(want), func() bool {
			got = said(f.get(nodesPath, f.alice).Body.Bytes())
			return maps.EqualFunc(got, want[0], func(a, b []string) bool { return a != nil && slices.Equal(a, b) })
		})
	}
	kept(map[string][]string{box.id: {}, laptop.id: {}})
	f.attach(t, box)
	f.attach(t, theirs)
	made := f.add(t, f.alice, "codex", "play", "")
	f.wait(t, f.alice, made, box, "synced")
	eventually(t, "box's own", func() bool { return len(f.accounts(t, f.alice).host(box).Local) == 2 })
	f.do(t, f.alice, http.MethodPost, "work/adopt", `{"node":"`+box.id+`"}`)
	// Not on a node that has not been there since, whatever that has by the key.
	kept(map[string][]string{box.id: {made, "work"}, laptop.id: {}})
	stop := f.attach(t, laptop)
	f.wait(t, f.alice, "work", laptop, "conflict")
	kept(map[string][]string{box.id: {made, "work"}, laptop.id: {made}})
	f.resolve(t, "work", laptop, "hub")
	f.wait(t, f.alice, "work", laptop, "synced")
	stop()
	// A node that is away, and an account that is out of use, are no less it.
	f.exclude(t, "work", box, true)
	f.do(t, f.alice, http.MethodDelete, made, "")
	f.wait(t, f.alice, made, box, "retired")
	kept(map[string][]string{box.id: {made, "work"}, laptop.id: {made, "work"}})

	// A token is told the same, and nobody of another's.
	token := f.makeToken(t, f.alice, `{"name":"cli"}`).Token
	if got := said(f.program(t.Context(), http.MethodGet, nodesPath, token).Body.Bytes()); !slices.Equal(got[box.id], []string{made, "work"}) {
		t.Fatal(got)
	}
	if got := said(f.get(nodesPath+"?all=true", f.root).Body.Bytes()); len(got) != 0 {
		t.Fatal("an administrator was told of others' accounts", got)
	}
	if got := said(f.get(nodesPath, f.bob).Body.Bytes()); len(got) != 1 || len(got[theirs.id]) != 0 {
		t.Fatal(got)
	}
}

func TestRemovingANodeLeavesItsAccounts(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	key := f.add(t, f.alice, "claude", "work", "Work")
	f.wait(t, f.alice, key, box, "synced")
	if w := f.ask(http.MethodDelete, "/hub/nodes/"+box.id, "", f.alice); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	f.do(t, f.alice, http.MethodDelete, key, "")
	if v := f.accounts(t, f.alice); len(v.Accounts) != 1 || !v.Accounts[0].Erased || len(v.Accounts[0].Nodes) != 0 || len(v.Nodes) != 0 {
		t.Fatalf("%+v", v)
	}
	time.Sleep(3 * mirrorInterval)
	box.holds(t, map[string]string{"work": "Work"})
}

func TestManagingAccounts(t *testing.T) {
	f := newAccountsHub(t)
	box := f.machine(t, f.alice, "box")
	key := f.add(t, f.alice, "claude", "work", "Work")
	at := "/" + key
	good := `{"agent":"claude","alias":"x"}`
	resolve, exclude := `{"node":"`+box.id+`","use":"hub"}`, `{"node":"`+box.id+`","excluded":true}`
	type check struct {
		name, method, path, body, session string
		code                              int
	}
	cases := []check{
		{"list signed out", "GET", "", "", "", 401},
		{"add signed out", "POST", "", good, "", 401},
		{"nothing to resolve", "POST", at + "/resolve", resolve, f.alice, 409},
		{"a node nobody has: resolve", "POST", at + "/resolve", `{"node":"` + uuid.NewString() + `","use":"hub"}`, f.alice, 404},
		{"a node nobody has: exclude", "POST", at + "/exclude", `{"node":"` + uuid.NewString() + `","excluded":true}`, f.alice, 404},
		{"neither version", "POST", at + "/resolve", `{"node":"` + box.id + `"}`, f.alice, 400},
		{"excluded or not", "POST", at + "/exclude", `{"node":"` + box.id + `"}`, f.alice, 400},
		{"restore what is there", "POST", at + "/restore", "", f.alice, 404},
		{"wrong method", "PUT", "", "", f.alice, 405},
		{"wrong method on one", "GET", at, "", f.alice, 405},
		{"wrong method on an action", "GET", at + "/adopt", "", f.alice, 405},
		{"nothing there", "POST", at + "/other", "", f.alice, 404},
		{"too deep", "POST", at + "/resolve/x", resolve, f.alice, 404},
		{"no such account", "DELETE", "/hub-x", "", f.alice, 404},
		{"no key", "DELETE", "/No_Key", "", f.alice, 404},
		{"nothing to change", "PATCH", at, `{}`, f.alice, 400},
		{"the key is not to be changed", "PATCH", at, `{"key":"x"}`, f.alice, 400},
		{"the agent is not to be changed", "PATCH", at, `{"agent":"codex"}`, f.alice, 400},
		{"bad alias", "PATCH", at, `{"alias":"My Work"}`, f.alice, 400},
		{"bad name", "PATCH", at, `{"name":" "}`, f.alice, 400},
		{"name of two lines", "PATCH", at, `{"name":"a\nb"}`, f.alice, 400},
		{"long description", "PATCH", at, `{"description":"` + strings.Repeat("x", maxAccountDesc+1) + `"}`, f.alice, 400},
		{"far too long", "PATCH", at, `{"description":"` + strings.Repeat("x", 20<<10) + `"}`, f.alice, 413},
		{"add: bad alias", "POST", "", `{"agent":"claude","alias":"X"}`, f.alice, 400},
		{"add: no agent", "POST", "", `{"alias":"x"}`, f.alice, 400},
		{"add: unknown backend", "POST", "", `{"agent":"claude","alias":"x","auth_backend":"api-key"}`, f.alice, 400},
		{"add: a key of one's own", "POST", "", `{"agent":"claude","alias":"x","key":"x"}`, f.alice, 400},
		{"add: taken", "POST", "", `{"agent":"claude","alias":"work"}`, f.alice, 409},
		{"add: not JSON", "POST", "", `alias=x`, f.alice, 400},
	}
	for who, session := range map[string]string{"another user": f.bob, "an administrator": f.root} {
		cases = append(cases,
			check{who + ": edit", "PATCH", at, `{"name":"x"}`, session, 404},
			check{who + ": remove", "DELETE", at, "", session, 404},
			check{who + ": restore", "POST", at + "/restore", "", session, 404},
			check{who + ": resolve", "POST", at + "/resolve", resolve, session, 404},
			check{who + ": exclude", "POST", at + "/exclude", exclude, session, 404},
			check{who + ": adopt", "POST", at + "/adopt", `{"node":"` + box.id + `"}`, session, 404})
	}
	for _, tc := range cases {
		if w := f.ask(tc.method, accountsPath+tc.path, tc.body, tc.session); w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	r := httptest.NewRequest(http.MethodDelete, identityOrigin+accountsPath+at, nil)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: f.alice})
	w := httptest.NewRecorder()
	if f.handler.ServeHTTP(w, r); w.Code != http.StatusForbidden {
		t.Fatal("removed without an origin:", w.Code)
	}
	for i := range hubstore.MaxAccounts - 1 {
		f.add(t, f.alice, "claude", fmt.Sprintf("a%d", i), "")
	}
	if w := f.ask("POST", accountsPath, `{"agent":"claude","alias":"more"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}
	if v := f.accounts(t, f.bob); len(v.Accounts) != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestAGatewayWithoutIdentitiesKeepsNoAccounts(t *testing.T) {
	h, _, token := hubFixture(t)
	session := hubSession(t, h, token)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		r := httptest.NewRequest(method, "http://127.0.0.1:7350"+accountsPath, nil)
		r.Header.Set("Origin", "http://127.0.0.1:7350")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code < 400 && strings.Contains(w.Header().Get("Content-Type"), "json") {
			t.Fatal(method, w.Code, w.Body)
		}
	}
}
