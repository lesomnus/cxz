//go:build !windows

package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/webconfig"
)

func askHost(t *testing.T, topics hostadmin.Topics, method, topic, body string, out any) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	topics.ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+topic, strings.NewReader(body)))
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(w.Code, w.Body, err)
		}
	}
	return w.Code, w.Body.String() + w.Header().Get(hostadmin.ChangeHeader)
}

func TestABrowserStagesTheGatewaysAddresses(t *testing.T) {
	root := t.TempDir()
	// Docker is not there to ask, which does not hide the rest.
	topics := hostadmin.Topics{"gateway": hostGateway{root, func(_ context.Context, _ string, cfg webconfig.Config, path string) (installer.WebState, error) {
		applied, pending := installer.WebApplied(root, cfg)
		return installer.WebState{ConfigPath: path, Origin: cfg.Origin, Listen: cfg.Listen, TLS: cfg.Certificate != "", Applied: applied, Pending: pending}, errors.New("no docker")
	}}}
	put := func(listen, origin, revision string) (int, string) {
		body, _ := json.Marshal(gatewayInput{installer.WebAddress{Listen: listen, Origin: origin}, revision})
		return askHost(t, topics, "PUT", "gateway", string(body), nil)
	}
	var v gatewayDocument
	if status, _ := askHost(t, topics, "GET", "gateway", "", &v); status != 200 || v.Editable || v.ConfigPath != "" {
		t.Fatal(status, v)
	}
	if status, said := put("127.0.0.1:1", "http://127.0.0.1:1", ""); status != 409 {
		t.Fatal(status, said)
	}

	path := webconfig.DefaultPath(root)
	secret := strings.Repeat("s", 40)
	for name, body := range map[string]string{
		"web.json":              `{"listen":"127.0.0.1:7350","origin":"http://127.0.0.1:7350","access_token_file":"token","connection_alias":"mine","host_changes":true}`,
		"web-installation.json": `{"listen":"127.0.0.1:7000","origin":"http://127.0.0.1:7000"}`,
		"token":                 secret,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, said := askHost(t, topics, "GET", "gateway", "", &v)
	if !v.Editable || v.Origin != "http://127.0.0.1:7350" || v.Applied.Origin != "http://127.0.0.1:7000" || v.Error != "no docker" || !slices.Contains(v.Pending, "host_changes") || strings.Contains(said, secret) {
		t.Fatal(said)
	}
	for _, address := range [][2]string{
		{"0.0.0.0:7350", "http://127.0.0.1:7350"},   // plaintext on a network
		{"127.0.0.1:0", "http://127.0.0.1:7350"},    // no port to publish
		{"localhost:7350", "http://127.0.0.1:7350"}, // no address to publish on
		{"127.0.0.1:7350", "http://cxz.example"},    // plaintext origin
		{"127.0.0.1:7350", "https://cxz.example"},   // no certificate
		{"127.0.0.1:7350", "http://127.0.0.1:7350/x"},
		{"", ""},
	} {
		if status, said := put(address[0], address[1], v.Revision); status != 422 {
			t.Errorf("%v: %d %s", address, status, said)
		}
	}
	if status, _ := put("127.0.0.1:7351", "http://127.0.0.1:7351", "old"); status != 409 {
		t.Fatal(status)
	}
	if status, said := put("127.0.0.1:7351", "http://127.0.0.1:7351", v.Revision); status != 200 || !strings.Contains(said, `"127.0.0.1:7350" to "127.0.0.1:7351"`) {
		t.Fatal(status, said)
	}
	cfg, err := webconfig.Load(path, false)
	if err != nil || cfg.Listen != "127.0.0.1:7351" || cfg.ConnectionAlias != "mine" || !cfg.HostChanges {
		t.Fatal(cfg, err)
	}
	if applied, err := os.ReadFile(filepath.Join(root, "web-installation.json")); err != nil || !strings.Contains(string(applied), "7000") {
		t.Fatal("what an update would apply was changed", string(applied), err)
	}
	// With a certificate, one for the host that people are to open.
	certificate := writeCertificate(t, filepath.Join(root, "cert.pem"), "cxz.example")
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	if err = webconfig.Set(path, map[string]any{"origin": "https://cxz.example", "tls_cert": "cert.pem", "tls_key": "key.pem"}); err != nil {
		t.Fatal(err)
	}
	askHost(t, topics, "GET", "gateway", "", &v)
	if status, said := put("0.0.0.0:7350", "https://other.example", v.Revision); status != 422 || !strings.Contains(said, "not for other.example") {
		t.Fatal(status, said)
	}
	if status, said := put("0.0.0.0:7350", "https://cxz.example:8443", v.Revision); status != 200 || strings.Contains(said, "PRIVATE") {
		t.Fatal(status, said)
	}
	// Nothing but the two addresses is taken, this setting least of all.
	if status, _ := askHost(t, topics, "PUT", "gateway", `{"listen":"127.0.0.1:1","origin":"http://127.0.0.1:1","host_changes":true}`, nil); status != 400 {
		t.Fatal(status)
	}
}
