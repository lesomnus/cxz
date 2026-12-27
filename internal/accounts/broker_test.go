package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/lesomnus/cxz/internal/projectid"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
)

func seedCentral(t *testing.T, root, account, subject, access string) {
	t.Helper()
	claims, _ := json.Marshal(map[string]string{"sub": "user-" + account})
	raw, _ := json.Marshal(map[string]any{"tokens": map[string]string{"id_token": "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".synthetic", "access_token": access, "refresh_token": "synthetic-refresh-secret", "account_id": subject}})
	if err := Install(centralRoot(root), account, "codex", raw); err != nil {
		t.Fatal(err)
	}
	pin, err := credentialSubject(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = core.WriteJSON(filepath.Join(Dir(centralRoot(root), account), "subject.json"), pin); err != nil {
		t.Fatal(err)
	}
}
func TestBrokerIsolationRefreshAndRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	projectRoot := t.TempDir()
	socket := filepath.Join(t.TempDir(), "broker.sock")
	seedCentral(t, root, "work", "subject-work", "synthetic-old")
	seedCentral(t, root, "personal", "subject-personal", "synthetic-personal")
	grant, err := IssueGrant(root, "codex", "project-a", "work")
	if err != nil {
		t.Fatal(err)
	}
	same, err := IssueGrant(root, "codex", "project-a", "work")
	if err != nil || same != grant {
		t.Fatal("grant retry", err)
	}
	other, err := IssueGrant(root, "codex", "project-b", "work")
	if err != nil || other.Capability == grant.Capability || other.Binding == grant.Binding {
		t.Fatal("project isolation", err)
	}
	if err = InstallGrant(projectRoot, grant); err != nil {
		t.Fatal(err)
	}
	grant.Socket = socket
	if err = core.WriteJSON(grantPath(projectRoot, "work"), grant); err != nil {
		t.Fatal(err)
	}
	var calls, active, maxActive atomic.Int32
	refresh := func(ctx context.Context, account string) error {
		n := active.Add(1)
		defer active.Add(-1)
		if n > maxActive.Load() {
			maxActive.Store(n)
		}
		time.Sleep(20 * time.Millisecond)
		calls.Add(1)
		seedCentral(t, root, account, "subject-work", "synthetic-fresh")
		return nil
	}
	server, err := StartBroker(root, socket, refresh)
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(previous string, refresh bool) (Token, error) {
		return FetchToken(ctx, projectRoot, "work", "project-a", grant.Binding, previous, refresh)
	}
	tok, err := fetch("", false)
	if err != nil || tok.AccessToken != "synthetic-old" {
		t.Fatal("initial token", err)
	}
	canonical := projectid.Canonical("project-a")
	for _, binding := range []string{grant.Binding, BindingID(canonical, "work", BrokeredAccessToken)} {
		if _, err := FetchToken(ctx, projectRoot, "work", canonical, binding, "", false); err != nil {
			t.Fatal("UUID migration disconnected existing grant", err)
		}
	}
	if _, err := FetchToken(ctx, projectRoot, "work", canonical, BindingID(canonical, "personal", BrokeredAccessToken), "", false); err == nil {
		t.Fatal("migration bridge accepted another account binding")
	}
	if _, err = fetch("subject-personal", true); err == nil {
		t.Fatal("cross-account refresh accepted")
	}
	if _, err = FetchToken(ctx, projectRoot, "work", "project-b", grant.Binding, "", false); err == nil {
		t.Fatal("cross-project accepted")
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := fetch("subject-work", true); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 3 || maxActive.Load() != 1 {
		t.Fatal("refresh not serialized")
	}
	if err = server.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = fetch("", false); err == nil {
		t.Fatal("manager outage silently accepted")
	}
	server, err = StartBroker(root, socket, refresh)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	tok, err = fetch("", false)
	if err != nil || tok.AccessToken != "synthetic-fresh" {
		t.Fatal("restart", err)
	}
	if _, err = os.Stat(filepath.Join(Config(projectRoot, "work"), "auth.json")); !os.IsNotExist(err) {
		t.Fatal("credentials copied to project")
	}
	raw, _ := os.ReadFile(grantPath(projectRoot, "work"))
	if strings.Contains(string(raw), "synthetic-refresh") || strings.Contains(string(raw), "synthetic-fresh") {
		t.Fatal("token persisted in grant")
	}
	grant.Capability = strings.Repeat("0", 64)
	_ = core.WriteJSON(grantPath(projectRoot, "work"), grant)
	if _, err = fetch("", false); err == nil {
		t.Fatal("forged capability accepted")
	}
}

func TestCentralLoginRejectsDifferentSubject(t *testing.T) {
	root := t.TempDir()
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "codex-fixture")
	script := `#!/bin/sh
printf '%s' '{"tokens":{"id_token":"e30.eyJzdWIiOiJ1c2VyLW90aGVyIn0.synthetic","access_token":"synthetic-new","refresh_token":"synthetic-refresh","account_id":"subject-work"}}' > "$CODEX_HOME/auth.json"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	seedCentral(t, root, "work", "subject-work", "synthetic-original")
	err := CentralLogin(context.Background(), "codex", LoginRequest{Root: root, Account: "work", Binary: binary, Env: os.Environ()})
	if err == nil || !strings.Contains(err.Error(), "different ChatGPT account") {
		t.Fatal("different subject login not rejected by identity check", err)
	}
	tok, err := CentralToken(root, "codex", "work")
	if err != nil || tok.AccessToken != "synthetic-original" {
		t.Fatal("existing login overwritten", err)
	}
}

func TestRevokeProjectGrantsPreservesOtherScopes(t *testing.T) {
	root := t.TempDir()
	seedCentral(t, root, "work", "subject-work", "synthetic-token")
	target, err := IssueGrant(root, "codex", "project-a", "work")
	if err != nil {
		t.Fatal(err)
	}
	other, err := IssueGrant(root, "codex", "project-b", "work")
	if err != nil {
		t.Fatal(err)
	}
	aux, err := IssueAuxiliaryGrant(root, "codex", "work")
	if err != nil {
		t.Fatal(err)
	}
	if err := RevokeProjectGrants(root, "project-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(capabilityPath(root, target.Capability)); !os.IsNotExist(err) {
		t.Fatal("target capability retained", err)
	}
	for _, g := range []Grant{other, aux} {
		if _, err := os.Stat(capabilityPath(root, g.Capability)); err != nil {
			t.Fatal("other grant removed", err)
		}
	}
	if _, err := CentralToken(root, "codex", "work"); err != nil {
		t.Fatal("central login removed", err)
	}
	if err := RevokeProjectGrants(root, "project-a"); err != nil {
		t.Fatal(err)
	}
}

// A project pod shares no volume with the manager: it is given the broker's
// network address, and the capability is what admits it, as on the socket.
func TestBrokerOverTCP(t *testing.T) {
	ctx := context.Background()
	root, projectRoot := t.TempDir(), t.TempDir()
	seedCentral(t, root, "work", "subject-work", "synthetic-access")
	socketGrant, err := IssueGrant(root, "codex", "project-a", "work")
	if err != nil || socketGrant.Socket != BrokerSocket {
		t.Fatal(socketGrant, err)
	}
	defer func(previous string) { BrokerAddress = previous }(BrokerAddress)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	BrokerAddress = "tcp://" + ln.Addr().String()
	srv := serveBroker(ln, root, func(context.Context, string) error { return nil })
	defer srv.Close()
	if closer, err := StartBrokerTCP(root, "127.0.0.1:0", nil); err != nil {
		t.Fatal(err)
	} else {
		closer.Close()
	}
	grant, err := IssueGrant(root, "codex", "project-a", "work")
	if err != nil {
		t.Fatal(err)
	}
	if grant.Capability != socketGrant.Capability || grant.Socket != BrokerAddress {
		t.Fatal("a reissued grant must keep its capability and follow the broker's address", grant)
	}
	if err = InstallGrant(projectRoot, grant); err != nil {
		t.Fatal(err)
	}
	tok, err := FetchToken(ctx, projectRoot, "work", "project-a", grant.Binding, "", false)
	if err != nil || tok.AccessToken != "synthetic-access" {
		t.Fatal(tok, err)
	}
	stolen := grant
	stolen.Capability = strings.Repeat("0", 64)
	if err = core.WriteJSON(grantPath(projectRoot, "work"), stolen); err != nil {
		t.Fatal(err)
	}
	if _, err = FetchToken(ctx, projectRoot, "work", "project-a", grant.Binding, "", false); err == nil {
		t.Fatal("a capability the broker never issued was served")
	}
	for _, bad := range []string{"tcp://", "tcp://host", "http://host:1", "/elsewhere.sock"} {
		g := grant
		g.Socket = bad
		if InstallGrant(t.TempDir(), g) == nil {
			t.Errorf("grant endpoint %q accepted", bad)
		}
	}
}

// TestHelperCentralLogin is the process a test starts to hold a login: it takes
// the account's lock as a login would and waits to be stopped.
func TestHelperCentralLogin(t *testing.T) {
	root := os.Getenv("CXZ_TEST_LOGIN_ROOT")
	if root == "" {
		t.Skip("helper process")
	}
	lock, err := centralLock(root, "work")
	if err != nil {
		os.Exit(3)
	}
	defer lock.Close()
	os.WriteFile(filepath.Join(Dir(centralRoot(root), "work"), loginHolder), []byte(strconv.Itoa(os.Getpid())), 0600)
	os.WriteFile(filepath.Join(root, "holding"), nil, 0600)
	time.Sleep(time.Minute)
	os.Exit(4)
}

func TestCentralLoginTakesOverAbandonedLogin(t *testing.T) {
	if _, err := os.Stat("/proc/self/cmdline"); err != nil {
		t.Skip("needs /proc")
	}
	root := t.TempDir()
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	seedCentral(t, root, "work", "subject-work", "synthetic-original")
	// The marker in argv is what identifies a login process.
	helper := exec.Command(os.Args[0], "-test.run=^TestHelperCentralLogin$", "_central-account-login")
	helper.Env = append(os.Environ(), "CXZ_TEST_LOGIN_ROOT="+root)
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- helper.Wait() }()
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(root, "holding")); err == nil {
			break
		}
		if i > 200 {
			helper.Process.Kill()
			t.Fatal("helper never held the lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	binary := filepath.Join(root, "codex-fixture")
	script := `#!/bin/sh
printf '%s' '{"tokens":{"id_token":"e30.eyJzdWIiOiJ1c2VyLXdvcmsifQ.synthetic","access_token":"synthetic-new","refresh_token":"synthetic-refresh","account_id":"subject-work"}}' > "$CODEX_HOME/auth.json"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := CentralLogin(context.Background(), "codex", LoginRequest{Root: root, Account: "work", Binary: binary, Env: os.Environ()}); err != nil {
		t.Fatal("a new login did not take over the abandoned one:", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("abandoned login still running")
	}
	if _, err := os.Stat(filepath.Join(Dir(centralRoot(root), "work"), loginHolder)); !os.IsNotExist(err) {
		t.Fatal("holder file left behind", err)
	}
}

func TestCentralLoginWaitsForOtherHolders(t *testing.T) {
	root := t.TempDir()
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	seedCentral(t, root, "work", "subject-work", "synthetic-original")
	// A refresh holds the lock and records no login: it is waited for, not stopped.
	lock, err := centralLock(root, "work")
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(300 * time.Millisecond); lock.Close() }()
	got, err := centralLoginLock(context.Background(), root, "work")
	if err != nil {
		t.Fatal(err)
	}
	got.Close()
}
