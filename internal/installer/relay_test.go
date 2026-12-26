package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/transport"
)

// What the relay is given decides what it can do when it is reached, so the
// arguments are worth asserting without Docker: the manager's socket and its own
// leaf, read-only, and nothing that would let it issue a credential or write.
func TestRelayContainerIsolation(t *testing.T) {
	v := transport.Installation{Owner: "fixture", Container: "manager", Image: "fixture:new", StateVolume: "fixture-state"}
	args, err := relayArgs(v, RelayConfig{Listen: "0.0.0.0:7349"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--name manager-remote", "--restart unless-stopped", "cxz.role=remote", "--read-only", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "--publish 0.0.0.0:7349:7349",
		"volume-subpath=run,readonly", "volume-subpath=pki/server,readonly",
		"--state /var/lib/cxz -x _expose-serve --listen 0.0.0.0:7349",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
	for _, bad := range []string{"docker.sock", "target=/var/lib/cxz,", "volume-subpath=pki,", "DAC_OVERRIDE"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("unsafe argument %s: %s", bad, joined)
		}
	}
	// A published port is how this is reached, so the address has to be one
	// Docker can publish: a fixed port on an IP, or every interface.
	if args, err = relayArgs(v, RelayConfig{Listen: "127.0.0.1:7443"}); err != nil || !strings.Contains(strings.Join(args, " "), "--publish 127.0.0.1:7443:7349") {
		t.Fatalf("%v %v", args, err)
	}
	if args, err = relayArgs(v, RelayConfig{Listen: "[::1]:7443"}); err != nil || !strings.Contains(strings.Join(args, " "), "[::1]:7443:7349") {
		t.Fatalf("%v %v", args, err)
	}
	for _, bad := range []string{"", ":0", ":65536", "localhost:7349", "7349", "0.0.0.0"} {
		if _, err = relayArgs(v, RelayConfig{Listen: bad}); err == nil {
			t.Fatalf("accepted listen %q", bad)
		}
	}
}

// Starting and stopping touch the relay that is there and nothing else: no
// certificate, no new container, and none of anybody else's.
func TestStartAndStopRelay(t *testing.T) {
	v, _, root := webFixture(t)
	log := fakeWebDocker(t, root)
	t.Setenv("WEB_TEST_ROLE", "remote")
	calls := func() string {
		b, _ := os.ReadFile(log)
		_ = os.Remove(log)
		return string(b)
	}
	if err := StopRelay(t.Context(), root); err == nil {
		t.Fatal("stopped a relay with no Manager installed")
	}
	if err := core.WriteJSON(filepath.Join(root, "installation.json"), v); err != nil {
		t.Fatal(err)
	}
	calls()
	if err := StopRelay(t.Context(), root); err != nil || !strings.Contains(calls(), "stop --time 10 old") {
		t.Fatal(err)
	}
	if err := StartRelay(t.Context(), root); err == nil || !strings.Contains(err.Error(), "cxz expose up") || strings.Contains(calls(), "start old") {
		t.Fatal("started a relay older than the Manager", err)
	}
	t.Setenv("WEB_TEST_IMAGE", "fixture:new")
	err := StartRelay(t.Context(), root)
	if made := calls(); err != nil || !strings.Contains(made, "start old") || strings.Contains(made, "_pki") || strings.Contains(made, "run -d") {
		t.Fatal(err, made)
	}
	t.Setenv("WEB_TEST_OWNER", "other")
	if err := StopRelay(t.Context(), root); err == nil || strings.Contains(calls(), "stop") {
		t.Fatal("stopped a container of another installation")
	}
	t.Setenv("WEB_TEST_MISSING", "1")
	if err := StartRelay(t.Context(), root); err == nil || !strings.Contains(err.Error(), "cxz expose up") {
		t.Fatal(err)
	}
}

func TestLookingAtARelayMakesNoRoot(t *testing.T) {
	v, _, root := webFixture(t)
	log := fakeWebDocker(t, root)
	t.Setenv("WEB_TEST_MISSING", "1")
	if err := core.WriteJSON(filepath.Join(root, "installation.json"), v); err != nil {
		t.Fatal(err)
	}
	s, err := LookAtRelay(t.Context(), root)
	b, _ := os.ReadFile(log)
	if err != nil || s.State != "not installed" || strings.Contains(string(b), "_pki") {
		t.Fatal(s, err, string(b))
	}
	if err := core.WriteJSON(filepath.Join(root, "relay-installation.json"), RelayConfig{Listen: "0.0.0.0:7349"}); err != nil {
		t.Fatal(err)
	}
	s, err = LookAtRelay(t.Context(), root)
	b, _ = os.ReadFile(log)
	if err != nil || s.Listen != "0.0.0.0:7349" || !strings.Contains(string(b), "_pki issued") {
		t.Fatal(s, err, string(b))
	}
}
