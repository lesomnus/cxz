//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/webconfig"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
)

// webConfigProbe replaces a subcommand's handler with the configuration step
// alone, so the resolution rules can be read without Docker.
func webConfigProbe(t *testing.T, root, sub string, read func(context.Context, *xli.Command) (webconfig.Config, error), args ...string) (webconfig.Config, xlitest.Result) {
	t.Helper()
	cmd := newRoot(root)
	var got webconfig.Config
	cmd.Commands.Get("web").Commands.Get(sub).Handler = onRun(func(ctx context.Context, c *xli.Command) error {
		var err error
		got, err = read(ctx, c)
		return err
	})
	return got, xlitest.Run(t, cmd, append([]string{"web", sub}, args...)...)
}

func TestWebSettingsComeFromFileThenFlags(t *testing.T) {
	for _, sub := range []string{"up", "serve"} {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, "web.json"), []byte(`{"listen":"127.0.0.1:7443","origin":"https://file.example","tls_cert":"cert.pem"}`), 0600)
		got, result := webConfigProbe(t, root, sub, readWebConfigValue, "--origin", "https://flag.example", "--listen", "0.0.0.0:7351")
		if result.Err != nil {
			t.Fatal(sub, result.Err)
		}
		if got.Origin != "https://flag.example" || got.Listen != "0.0.0.0:7351" || got.Certificate != filepath.Join(root, "cert.pem") {
			t.Fatalf("%s: %+v", sub, got)
		}
	}
}

func TestWebSavedSettingsAndExplicitConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "web-installation.json"), []byte(`{"origin":"https://saved.example","tls_key":"saved.key"}`), 0600); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(t.TempDir(), "custom.json")
	os.WriteFile(custom, []byte(`{"origin":"https://custom.example","tls_key":"custom.key"}`), 0600)
	for _, tc := range []struct {
		args        []string
		origin, key string
	}{
		{nil, "https://saved.example", filepath.Join(root, "saved.key")},
		{[]string{"--config", custom}, "https://custom.example", filepath.Join(filepath.Dir(custom), "custom.key")},
	} {
		got, result := webConfigProbe(t, root, "serve", readWebConfigValue, tc.args...)
		if result.Err != nil || got.Origin != tc.origin || got.Key != tc.key {
			t.Fatalf("%+v %v", got, result.Err)
		}
	}
}

// With nothing configured, `web up` writes what a desktop needs instead of
// reporting a usage error: a token, and a loopback origin that asks for no
// certificate. The files it writes are private, and it writes them once.
func TestWebUpGeneratesALoopbackConfiguration(t *testing.T) {
	root := t.TempDir()
	got, result := webConfigProbe(t, root, "up", webUpConfig)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if got.Origin != "http://127.0.0.1:7350" || got.Listen != "127.0.0.1:7350" {
		t.Fatalf("%+v", got)
	}
	if got.Certificate != "" || got.Key != "" {
		t.Fatal("a loopback default asked for a certificate:", got.Certificate, got.Key)
	}
	if _, err := got.Runtime(); err != nil {
		t.Fatal("the generated configuration does not serve:", err)
	}
	for _, name := range []string{"web.json", "web-token"} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s is %v", name, info.Mode().Perm())
		}
	}
	if !strings.Contains(result.Stderr, "web-token") || !strings.Contains(result.Stderr, "web.json") {
		t.Fatal("generation was silent:", result.Stderr)
	}
	// The token may already be in a browser, and the file may already have been
	// edited, so a second run adopts both rather than replacing them.
	token, err := os.ReadFile(filepath.Join(root, "web-token"))
	if err != nil {
		t.Fatal(err)
	}
	again, result := webConfigProbe(t, root, "up", webUpConfig)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if strings.Contains(result.Stderr, "Generated") {
		t.Fatal("a second run rewrote the configuration:", result.Stderr)
	}
	if again.TokenFile != filepath.Join(root, "web-token") {
		t.Fatalf("%+v", again)
	}
	if later, _ := os.ReadFile(filepath.Join(root, "web-token")); string(later) != string(token) {
		t.Fatal("the token changed under a signed-in browser")
	}
}

// A named configuration is a claim that it exists. Generating one instead would
// hide a typo in --config behind a gateway nobody asked for.
func TestWebUpDoesNotGenerateForANamedConfig(t *testing.T) {
	root := t.TempDir()
	_, result := webConfigProbe(t, root, "up", webUpConfig, "--config", filepath.Join(root, "absent.json"))
	if result.Err == nil {
		t.Fatal("a missing named configuration was accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "web.json")); err == nil {
		t.Fatal("a named configuration generated the default one")
	}
}

// Plaintext is allowed because a loopback address is not a network. Asking for
// it on an address that is one is refused where the listener is bound.
func TestWebServeRefusesPlaintextOnANetworkAddress(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "web.json"), []byte(`{"listen":"0.0.0.0:7350","origin":"http://127.0.0.1:7350","access_token_file":"token"}`), 0600)
	os.WriteFile(filepath.Join(root, "token"), []byte(strings.Repeat("a", 64)), 0600)
	cmd := newRoot(root)
	result := xlitest.Run(t, cmd, "web", "serve")
	if result.Err == nil || !strings.Contains(result.Err.Error(), "loopback") {
		t.Fatal("plaintext on every interface was accepted:", result.Err)
	}
}

// Nothing configured anywhere is an absent configuration, not a malformed one.
func TestWebServeNamesTheCommandThatWritesAConfiguration(t *testing.T) {
	result := xlitest.Run(t, newRoot(t.TempDir()), "web", "serve")
	if result.Err == nil || !strings.Contains(result.Err.Error(), "cxz web up") {
		t.Fatal(result.Err)
	}
}

func TestWebStatusReadsConfigurationWithoutAManager(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "web.json"), []byte(`{"listen":"127.0.0.1:7350","origin":"http://127.0.0.1:7350","access_token_file":"web-token"}`), 0600)
	result := xlitest.Run(t, newRoot(root), "web", "status", "--format", "json")
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	var state struct {
		ConfigPath   string `json:"config_path"`
		Origin       string `json:"origin"`
		TLS          bool   `json:"tls"`
		TokenPresent bool   `json:"token_present"`
		State        string `json:"state"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &state); err != nil {
		t.Fatal(err, result.Stdout)
	}
	if state.ConfigPath != filepath.Join(root, "web.json") || state.Origin != "http://127.0.0.1:7350" || state.TLS {
		t.Fatalf("%+v", state)
	}
	if state.TokenPresent {
		t.Fatal("a missing token was reported as present")
	}
	if !strings.Contains(state.State, "not installed") {
		t.Fatal("status did not say the Manager is absent:", state.State)
	}
	table := xlitest.Run(t, newRoot(root), "web", "status")
	if table.Err != nil || !strings.Contains(table.Stdout, "http (loopback)") || !strings.Contains(table.Stdout, "(missing)") {
		t.Fatalf("%q %v", table.Stdout, table.Err)
	}
}

func readWebConfigValue(ctx context.Context, c *xli.Command) (webconfig.Config, error) {
	cfg, _, err := readWebConfig(ctx, c)
	return cfg, err
}

// What is saved is not what is served until `cxz web up` applies it.
func TestWebStatusTellsSavedFromServing(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for path, body := range map[string]string{
		filepath.Join(bin, "docker"): `#!/bin/sh
case "$1 $2" in
"ps "*) echo web;;
"inspect m") printf '[{"Id":"m","Config":{"Image":"cxz:1","Labels":{"cxz.owner":"me","cxz.role":"daemon"}},"State":{"Running":true,"Status":"running"}}]';;
*) printf '[{"Id":"web","Config":{"Image":"cxz:1","Labels":{"cxz.owner":"me","cxz.role":"web"}},"State":{"Running":true,"Status":"running"},"Mounts":[{"Destination":"%s"}]}]' "$CXZ_TEST_MOUNT";;
esac
`,
		filepath.Join(root, "installation.json"):     `{"owner":"me","container":"m","image":"cxz:1"}`,
		filepath.Join(root, "web.json"):              `{"listen":"127.0.0.1:7351","origin":"http://127.0.0.1:7351","access_token_file":"web-token","host_changes":true}`,
		filepath.Join(root, "web-installation.json"): `{"listen":"127.0.0.1:7350","origin":"http://127.0.0.1:7350","access_token_file":"web-token","connection_id":"01a2aa93-b870-821c-bd07-7cc2607e4b66"}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	got := xlitest.Run(t, newRoot(root), "web", "status")
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	for _, want := range []string{
		`origin +http://127.0.0.1:7351 \(saved, applies after cxz web up\)`,
		`published +127.0.0.1:7351 \(saved, applies after cxz web up\)`,
		`serving +http://127.0.0.1:7350 on 127.0.0.1:7350`,
		`not applied +host_changes: saved, applies after cxz web up`,
		`audit +in the gateway's log only, .* until cxz web up`,
	} {
		if !regexp.MustCompile(want).MatchString(got.Stdout) {
			t.Errorf("no %s in\n%s", want, got.Stdout)
		}
	}
	// Once it is applied there is nothing to tell apart.
	t.Setenv("CXZ_TEST_MOUNT", "/web/audit")
	applied, err := webconfig.Load(filepath.Join(root, "web.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	applied.ConnectionID = "01a2aa93-b870-821c-bd07-7cc2607e4b66"
	data, _ := json.Marshal(applied)
	if err = os.WriteFile(filepath.Join(root, "web-installation.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if got = xlitest.Run(t, newRoot(root), "web", "status"); got.Err != nil || strings.Contains(got.Stdout, "appli") || strings.Contains(got.Stdout, "serving") || strings.Contains(got.Stdout, "audit") {
		t.Error(got.Err, got.Stdout)
	}
}

func TestWebAuditShowsWhoChangedTheHost(t *testing.T) {
	root := t.TempDir()
	if got := xlitest.Run(t, newRoot(root), "web", "audit"); got.Err != nil || got.Stdout != "" || !strings.Contains(got.Stderr, "cxz web status") {
		t.Fatal(got)
	}
	log, err := hostAudit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, what := range []string{"removed share/a\x1b[31m", "", "automatic updates off"} {
		status := 200
		if what == "" {
			status = 403
		}
		if err = log.Append(hostaudit.Entry{Time: time.Unix(int64(i+1), 0), At: "this installation", Who: "its owner", From: "192.0.2.1:1", Method: "PUT", Path: "/host/share/file", Status: status, What: what}); err != nil {
			t.Fatal(err)
		}
	}
	got := xlitest.Run(t, newRoot(root), "web", "audit")
	if got.Err != nil || strings.Count(got.Stdout, "\n") != 4 || !strings.Contains(got.Stdout, "403     PUT /host/share/file") || strings.Contains(got.Stdout, "\x1b") {
		t.Fatalf("%v %q", got.Err, got.Stdout)
	}
	if got = xlitest.Run(t, newRoot(root), "web", "audit", "--tail", "1"); got.Err != nil || strings.Contains(got.Stdout, "share") || !strings.Contains(got.Stdout, "automatic updates off") {
		t.Fatal(got)
	}
	var v auditDocument
	if got = xlitest.Run(t, newRoot(root), "web", "audit", "--tail", "2", "--format", "json"); got.Err != nil || json.Unmarshal([]byte(got.Stdout), &v) != nil || len(v.Entries) != 2 {
		t.Fatal(got)
	}
	if got = xlitest.Run(t, newRoot(root), "web", "audit", "--tail", "0"); got.Err == nil {
		t.Fatal("no entry was asked for and it did not say so")
	}
	// A browser sees the same and changes none of it.
	topics := hostTopics(root)
	if status, said := askHost(t, topics, "GET", "audit", "", &v); status != 200 || len(v.Entries) != 3 {
		t.Fatal(status, said)
	}
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		if status, _ := askHost(t, topics, method, "audit", "{}", nil); status < 400 {
			t.Error(method, status)
		}
	}
}
