package installer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webconfig"
	"github.com/lesomnus/cxz/internal/webui"
)

func webFixture(t *testing.T) (transport.Installation, webconfig.Config, string) {
	t.Helper()
	root := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"test"}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := x509.MarshalECPrivateKey(key)
	c := webconfig.Config{Listen: "127.0.0.1:7350", Origin: "https://test:7350", Certificate: filepath.Join(root, "cert"), Key: filepath.Join(root, "key"), TokenFile: filepath.Join(root, "token")}
	os.WriteFile(c.Certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600)
	os.WriteFile(c.Key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: priv}), 0600)
	os.WriteFile(c.TokenFile, []byte(strings.Repeat("a", 64)), 0600)
	v := transport.Installation{Owner: "fixture", Container: "manager", Image: "fixture:new", StateVolume: "fixture-state"}
	return v, c, root
}

func TestWebContainerIsolation(t *testing.T) {
	v, c, root := webFixture(t)
	editorDir := filepath.Join(root, "configuration-editor")
	args, err := webArgs(v, c, editorDir, filepath.Join(root, "web-audit"), "", "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--restart unless-stopped", "--publish 127.0.0.1:7350:7350", "volume-subpath=run,readonly", "--read-only", "--cap-drop=ALL", "cxz.role=web", "--state /var/lib/cxz -x _web-serve"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
	for _, bad := range []string{"docker.sock", "target=/var/lib/cxz,", "aaaaaaaa"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("unsafe argument %s", bad)
		}
	}
	if !strings.Contains(joined, "source="+filepath.Join(root, "web-audit")+",target=/web/audit -e CXZ_WEB_AUDIT_DIR=/web/audit") {
		t.Fatal("what changes the host is not recorded outside of the container", joined)
	}
	if !strings.Contains(joined, "source="+editorDir+",target=/web/configuration-editor,readonly") ||
		strings.Contains(joined, "source="+root+",") {
		t.Fatalf("unexpected configuration editor mount: %s", joined)
	}
	c.Listen = "[::1]:7443"
	args, err = webArgs(v, c, "", "", "", "")
	if err != nil || !strings.Contains(strings.Join(args, " "), "[::1]:7443:7350") {
		t.Fatalf("%v %v", args, err)
	}
	for _, bad := range []string{":0", ":65536", "localhost:7350", "7350"} {
		c.Listen = bad
		if _, err = webArgs(v, c, "", "", "", ""); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

// A plaintext gateway carries no certificate to mount or name, and is only safe
// because the port it is published on cannot be reached from a network. The
// publish address is where that has to be checked: inside its own namespace the
// gateway binds every interface.
func TestPlaintextWebPublishesOnlyOnLoopback(t *testing.T) {
	v, c, _ := webFixture(t)
	c.Certificate, c.Key = "", ""
	c.Origin = "http://127.0.0.1:7350"
	args, err := webArgs(v, c, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--publish 127.0.0.1:7350:7350", "target=/web/token,readonly", "--origin http://127.0.0.1:7350"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
	for _, bad := range []string{"--tls-cert", "--tls-key", "certificate.pem", "key.pem"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("plaintext gateway still carries %s: %s", bad, joined)
		}
	}
	for _, exposed := range []string{"0.0.0.0:7350", "192.0.2.10:7350", ":7350"} {
		c.Listen = exposed
		if _, err = webArgs(v, c, "", "", "", ""); err == nil {
			t.Fatalf("published plaintext on %s", exposed)
		}
	}
}

func TestHostChangesReachTheContainerOnlyWhenOn(t *testing.T) {
	v, c, _ := webFixture(t)
	for _, on := range []bool{false, true} {
		c.HostChanges = on
		args, err := webArgs(v, c, "", "", "", "")
		// An image from before the flag still starts while it is off.
		if err != nil || strings.Contains(strings.Join(args, " "), "--host-changes") != on {
			t.Fatalf("%v: %v %v", on, args, err)
		}
	}
}

func fakeWebDocker(t *testing.T, root string) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(root, "calls")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("WEB_TEST_ROOT", root)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$WEB_TEST_ROOT/calls"
case "$1" in
 ps) if [ ! -e "$WEB_TEST_ROOT/renamed" ] && [ "$WEB_TEST_MISSING" != 1 ]; then echo old; fi;;
 inspect) if [ "$2" = manager ]; then printf '[{"Id":"manager","Config":{"Image":"fixture:new","Labels":{"cxz.owner":"fixture","cxz.role":"daemon"}},"State":{"Running":true},"Mounts":[{"Type":"volume","Name":"fixture-state","Destination":"/var/lib/cxz"}]}]'; exit 0; fi
          printf '[{"Id":"old","Config":{"Image":"%s","Labels":{"cxz.owner":"%s","cxz.role":"%s"}},"State":{"Running":%s},"Mounts":[{"Destination":"%s"}]}]' "${WEB_TEST_IMAGE:-fixture:old}" "${WEB_TEST_OWNER:-fixture}" "${WEB_TEST_ROLE:-web}" "${WEB_TEST_RUNNING:-true}" "${WEB_TEST_MOUNT:-/web/token}";;
 exec) if [ "$3" = cat ]; then [ -n "$WEB_TEST_ATTACH" ] || exit 1; printf '%s' "$WEB_TEST_ATTACH"; fi;;
 rename) if [ "$3" = manager-web ]; then rm -f "$WEB_TEST_ROOT/renamed"; else touch "$WEB_TEST_ROOT/renamed"; fi;;
 run) case "$*" in *cxz.role=network-lock*) printf 'locked\n'; cat >/dev/null; exit 0;; esac
      if [ "$WEB_TEST_UNSUPPORTED" = 1 ]; then exit 1; fi
      if [ "$2" = -d ] && [ "$WEB_TEST_FAIL" = 1 ]; then exit 1; fi;;
 *) ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return log
}

func TestWebRefreshLifecycle(t *testing.T) {
	for _, scenario := range []string{"uninstalled", "missing", "stopped", "foreign", "success", "stale-metadata", "current", "unrecorded", "unsupported", "rollback"} {
		t.Run(scenario, func(t *testing.T) {
			v, c, root := webFixture(t)
			log := fakeWebDocker(t, root)
			if scenario == "stale-metadata" {
				v.Image = "fixture:old"
			}
			if err := core.WriteJSON(filepath.Join(root, "installation.json"), v); err != nil {
				t.Fatal(err)
			}
			if scenario != "uninstalled" {
				if err := core.WriteJSON(filepath.Join(root, "web-installation.json"), c); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "missing":
				t.Setenv("WEB_TEST_MISSING", "1")
			case "current":
				t.Setenv("WEB_TEST_IMAGE", "fixture:new")
				t.Setenv("WEB_TEST_MOUNT", "/web/audit")
			case "unrecorded":
				// The Manager replaced an older one, with what that one had.
				t.Setenv("WEB_TEST_IMAGE", "fixture:new")
			case "stopped":
				t.Setenv("WEB_TEST_RUNNING", "false")
			case "foreign":
				t.Setenv("WEB_TEST_OWNER", "other")
			case "unsupported":
				t.Setenv("WEB_TEST_UNSUPPORTED", "1")
			case "rollback":
				t.Setenv("WEB_TEST_FAIL", "1")
			}
			err := RefreshWebLocked(context.Background(), root, io.Discard)
			wantErr := scenario == "foreign" || scenario == "unsupported" || scenario == "rollback"
			if (err != nil) != wantErr {
				t.Fatalf("err=%v", err)
			}
			b, _ := os.ReadFile(log)
			calls := string(b)
			if scenario == "success" || scenario == "stale-metadata" || scenario == "unrecorded" {
				if !strings.Contains(calls, "exec manager-web curl") || !strings.Contains(calls, "rm old") || !strings.Contains(calls, "fixture:new --state") {
					t.Fatal(calls)
				}
			} else if scenario == "rollback" {
				if !strings.Contains(calls, "rename old manager-web\nstart old") {
					t.Fatal(calls)
				}
			} else if strings.Contains(calls, "rename ") || strings.Contains(calls, "stop ") || strings.Contains(calls, "run -d") {
				t.Fatal(calls)
			}
		})
	}
}

func TestServiceStatusUsesLiveManagerImageWithoutRewritingHostMetadata(t *testing.T) {
	for _, role := range []string{"web", "remote"} {
		t.Run(role, func(t *testing.T) {
			v, c, root := webFixture(t)
			v.Image = "fixture:old"
			fakeWebDocker(t, root)
			t.Setenv("WEB_TEST_ROLE", role)
			path := filepath.Join(root, "installation.json")
			if err := core.WriteJSON(path, v); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(path)
			if role == "web" {
				status, err := WebStatus(t.Context(), root, c, "config")
				if err != nil || status.ManagerImage != "fixture:new" || !status.NeedsRefresh {
					t.Fatalf("%+v %v", status, err)
				}
			} else {
				status, err := RelayStatus(t.Context(), root)
				if err != nil || status.ManagerImage != "fixture:new" || !status.NeedsRefresh {
					t.Fatalf("%+v %v", status, err)
				}
			}
			after, _ := os.ReadFile(path)
			if string(before) != string(after) {
				t.Fatal("host metadata changed")
			}
		})
	}
}

// The hub's name in the configuration says nothing about whether it took this
// gateway; only the gateway knows.
func TestWebStatusReportsTheAttachment(t *testing.T) {
	v, c, root := webFixture(t)
	fakeWebDocker(t, root)
	if err := core.WriteJSON(filepath.Join(root, "installation.json"), v); err != nil {
		t.Fatal(err)
	}
	status := func() webui.AttachState {
		t.Helper()
		s, err := WebStatus(t.Context(), root, c, "config")
		if err != nil {
			t.Fatal(err)
		}
		return s.Hub
	}
	if s := status(); s.State != "not configured" || s.Hub != "" {
		t.Fatalf("%+v", s)
	}
	c.Hub = &webconfig.Hub{Origin: "https://hub.example", TokenFile: c.TokenFile}
	args, err := webArgs(v, c, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(args, " "); !strings.Contains(joined, "--tmpfs "+webui.AttachStateDir+":") || !strings.Contains(joined, webui.AttachStateEnv+"="+webui.AttachStatePath) {
		t.Fatal(joined)
	}
	// A gateway from before it kept this.
	if s := status(); s.State != "unknown" || s.Hub != "https://hub.example" || s.LastError == "" {
		t.Fatalf("%+v", s)
	}
	t.Setenv("WEB_TEST_ATTACH", `{"hub":"https://hub.example","state":"retrying","since":"2026-01-02T03:04:05Z","last_error":"hub refused attach: 401"}`)
	if s := status(); s.State != "retrying" || s.LastError != "hub refused attach: 401" || s.Since == nil || s.Since.Year() != 2026 {
		t.Fatalf("%+v", s)
	}
	t.Setenv("WEB_TEST_RUNNING", "false")
	if s := status(); s.State != "gateway is not running" {
		t.Fatalf("%+v", s)
	}
}

// A gateway that fronts other connections has to be able to read them, and to
// read each one's token. Neither is derivable inside the container from a
// host path, so both are mounted and named where they land.
func TestWebContainerReceivesTheConnectionsItFronts(t *testing.T) {
	v, c, root := webFixture(t)
	far := filepath.Join(root, "far-token")
	if err := os.WriteFile(far, []byte(strings.Repeat("b", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	c.Connections = []webconfig.Connection{{Name: "far", Origin: "https://far.example", TokenFile: far}}
	generated, err := webconfig.WriteConnections(root, c.Connections)
	if err != nil {
		t.Fatal(err)
	}
	args, err := webArgs(v, c, "", "", generated, "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"source=" + far + ",target=" + webconfig.ConnectionTokenDir + "/far,readonly",
		"source=" + generated + ",target=" + webconfig.ConnectionsPath + ",readonly",
		"--connections-file " + webconfig.ConnectionsPath,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
	// What the container reads names the mounted token, not the host's.
	fronted, err := webconfig.LoadConnections(generated)
	if err != nil {
		t.Fatal(err)
	}
	if len(fronted) != 1 || fronted[0].TokenFile != webconfig.ConnectionTokenDir+"/far" {
		t.Fatalf("token path was not rewritten: %+v", fronted)
	}
	if fronted[0].Origin != "https://far.example" || fronted[0].Name != "far" {
		t.Fatalf("connection did not survive: %+v", fronted[0])
	}
	// The token itself is not written into the file the container reads.
	body, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "bbbb") || strings.Contains(string(body), root) {
		t.Fatalf("the generated file leaks a secret or a host path: %s", body)
	}

	// Nothing to front leaves no file behind for a later gateway to read.
	c.Connections = nil
	if generated, err = webconfig.WriteConnections(root, nil); err != nil || generated != "" {
		t.Fatalf("%q %v", generated, err)
	}
	if args, err = webArgs(v, c, "", "", generated, ""); err != nil {
		t.Fatal(err)
	}
	if joined = strings.Join(args, " "); strings.Contains(joined, "connections") {
		t.Fatalf("a gateway with nothing to front was given connections: %s", joined)
	}
}

// An attaching gateway reads its hub credential where it is mounted, never
// from a host path.
func TestWebContainerReceivesItsHub(t *testing.T) {
	v, c, root := webFixture(t)
	token := filepath.Join(root, "hub-token")
	if err := os.WriteFile(token, []byte(strings.Repeat("h", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	c.Hub = &webconfig.Hub{Origin: "https://cxz.example", TokenFile: token}
	args, err := webArgs(v, c, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"source=" + token + ",target=" + webconfig.HubTokenPath + ",readonly",
		"--hub https://cxz.example --hub-token-file " + webconfig.HubTokenPath,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
	if strings.Contains(joined, "hub-ca") {
		t.Fatalf("a CA was passed without one configured: %s", joined)
	}
}

// The one thing an installed gateway may write is the hub's own directory. The
// provider's secret is mounted like the token, and the settings it reads name
// where both landed.
func TestWebContainerReceivesItsIdentity(t *testing.T) {
	v, c, root := webFixture(t)
	secret := filepath.Join(root, "oidc-secret")
	if err := os.WriteFile(secret, []byte("provider-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(root, "provider-ca.pem")
	c.Identity = &webconfig.Identity{StateDir: filepath.Join(root, "hub"), Roster: &webconfig.Roster{KeyFile: filepath.Join(root, "roster-key"), CAFile: ca, Address: "roster.example:443"}, OIDC: &webconfig.OIDC{Issuer: "https://login.example", ClientID: "cxz", ClientSecretFile: secret, CAFile: ca}}
	generated, err := webconfig.WriteIdentity(root, c.Identity)
	if err != nil {
		t.Fatal(err)
	}
	args, err := webArgs(v, c, "", "", "", generated)
	if err != nil {
		t.Fatal(err)
	}
	writable := 0
	for i, arg := range args {
		if arg != "--mount" || strings.HasSuffix(args[i+1], ",readonly") {
			continue
		}
		writable++
		if want := "type=bind,source=" + c.Identity.StateDir + ",target=/web/hub"; args[i+1] != want {
			t.Fatalf("writable mount %s, want %s", args[i+1], want)
		}
	}
	joined := strings.Join(args, " ")
	if writable != 1 || !strings.Contains(joined, "--read-only") {
		t.Fatalf("%d writable mounts: %s", writable, joined)
	}
	for _, want := range []string{
		"source=" + secret + ",target=/web/oidc-client-secret,readonly",
		"source=" + filepath.Join(root, "roster-key") + ",target=/web/roster-key,readonly",
		"source=" + ca + ",target=/web/roster-ca.pem,readonly",
		"source=" + ca + ",target=/web/oidc-ca.pem,readonly",
		"source=" + generated + ",target=/web/identity.json,readonly",
		"--identity-file /web/identity.json",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
	read, err := webconfig.LoadIdentity(generated)
	if err != nil {
		t.Fatal(err)
	}
	if read.StateDir != "/web/hub" || read.OIDC.ClientSecretFile != "/web/oidc-client-secret" || read.OIDC.CAFile != "/web/oidc-ca.pem" || read.OIDC.Issuer != "https://login.example" || read.Roster.KeyFile != "/web/roster-key" || read.Roster.CAFile != "/web/roster-ca.pem" {
		t.Fatalf("%+v %+v", read, read.OIDC)
	}
	if c.Identity.StateDir != filepath.Join(root, "hub") || c.Identity.OIDC.ClientSecretFile != secret {
		t.Fatal("the host's own settings were rewritten")
	}
	body, _ := os.ReadFile(generated)
	if strings.Contains(string(body), root) || strings.Contains(string(body), "provider-secret") {
		t.Fatalf("the generated file leaks a secret or a host path: %s", body)
	}

	c.Identity.OIDC.CAFile = ""
	if generated, err = webconfig.WriteIdentity(root, c.Identity); err != nil {
		t.Fatal(err)
	}
	if read, err = webconfig.LoadIdentity(generated); err != nil || read.OIDC.CAFile != "" {
		t.Fatal("a CA was named without one configured", err)
	}
	if args, err = webArgs(v, c, "", "", "", generated); err != nil || strings.Contains(strings.Join(args, " "), "oidc-ca") {
		t.Fatalf("a CA was mounted without one configured: %v %v", args, err)
	}

	c.Identity = nil
	if generated, err = webconfig.WriteIdentity(root, nil); err != nil || generated != "" {
		t.Fatalf("%q %v", generated, err)
	}
	if _, err = os.Stat(filepath.Join(root, "web-identity.json")); !os.IsNotExist(err) {
		t.Fatal("previous identity settings were left behind", err)
	}
	if args, err = webArgs(v, c, "", "", "", ""); err != nil || strings.Contains(strings.Join(args, " "), "identity") {
		t.Fatalf("%v %v", args, err)
	}
}

// Replacing the gateway prepares the directory it will write to, before the
// one that is running is touched.
func TestWebReplacementPreparesTheHubsDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, dir string
		ok        bool
	}{{"its own", "hub", true}, {"the installation's", ".", false}} {
		t.Run(tc.name, func(t *testing.T) {
			v, c, root := webFixture(t)
			log := fakeWebDocker(t, root)
			c.Identity = &webconfig.Identity{StateDir: filepath.Join(root, tc.dir)}
			err := replaceWeb(t.Context(), root, v, c, io.Discard)
			calls, _ := os.ReadFile(log)
			if !tc.ok {
				if err == nil || strings.Contains(string(calls), "stop ") {
					t.Fatalf("%v %s", err, calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(filepath.Join(root, "hub", "hub.db")); err != nil || info.Mode().Perm() != 0600 {
				t.Fatal(info, err)
			}
			if !strings.Contains(string(calls), "target=/web/hub ") {
				t.Fatalf("%s", calls)
			}
		})
	}
}
