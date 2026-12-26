package webconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "web.json")
	cfg, err := Load(path, true)
	if err != nil || cfg.Listen != "127.0.0.1:7350" {
		t.Fatalf("%+v %v", cfg, err)
	}
	if _, err = Load(path, false); err == nil {
		t.Fatal("missing explicit config accepted")
	}
	if err = os.WriteFile(path, []byte(`{"origin":"https://test:7350","tls_cert":"cert.pem","tls_key":"key.pem","access_token_file":"token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Certificate != filepath.Join(dir, "cert.pem") || cfg.TokenFile != filepath.Join(dir, "token") || cfg.Listen != "127.0.0.1:7350" {
		t.Fatalf("%+v", cfg)
	}
	for _, bad := range []string{`{"tls_certt":"oops"}`, `{} {}`, `{"listen":5}`} {
		os.WriteFile(path, []byte(bad), 0600)
		if _, err = Load(path, false); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestConnectionsBecomeWhatTheGatewayFronts(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "token")
	far := filepath.Join(dir, "far-token")
	for _, p := range []string{own, far} {
		if err := os.WriteFile(p, []byte(strings.Repeat("a", 64)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := Config{
		Listen: "127.0.0.1:7350", Origin: "http://127.0.0.1:7350", TokenFile: own,
		Connections: []Connection{{
			Name: "far", ID: "3f1a232d-563f-416d-aea4-844b3a39ec4f",
			Origin: "https://far.cxz.example", TokenFile: far,
		}},
	}
	v, err := base.Runtime()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Connections) != 1 {
		t.Fatalf("connections = %d", len(v.Connections))
	}
	got := v.Connections[0]
	if got.Name != "far" || got.Origin != "https://far.cxz.example" || got.TokenFile != far {
		t.Fatal("wrong connection", got)
	}
	if got.ID.String() != "3f1a232d-563f-416d-aea4-844b3a39ec4f" {
		t.Fatal("id was not carried", got.ID)
	}

	// A name the browser cannot put in a path is refused rather than quietly
	// dropped from the catalogue: the connection would be unreachable.
	bad := base
	bad.Connections = []Connection{{Name: "My_Box", Origin: "https://far.cxz.example", TokenFile: far}}
	if _, err = bad.Runtime(); err == nil {
		t.Fatal("a name that cannot be a path segment was accepted")
	}
	// Without a token this gateway cannot sign in to it, so there is nothing to
	// front.
	bad.Connections = []Connection{{Name: "far", Origin: "https://far.cxz.example"}}
	if _, err = bad.Runtime(); err == nil {
		t.Fatal("a connection with no access token was accepted")
	}
	bad.Connections = []Connection{{Name: "far", ID: "not-a-uuid", Origin: "https://far.cxz.example", TokenFile: far}}
	if _, err = bad.Runtime(); err == nil {
		t.Fatal("a connection with an unparseable id was accepted")
	}
}

func TestAHubIsWhereTheGatewayAttaches(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "token")
	hubToken := filepath.Join(dir, "hub-token")
	for _, p := range []string{own, hubToken} {
		if err := os.WriteFile(p, []byte(strings.Repeat("h", 64)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "web.json")
	if err := os.WriteFile(path, []byte(`{"origin":"http://127.0.0.1:7350","access_token_file":"token","hub":{"origin":"https://cxz.example","token_file":"hub-token"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Hub == nil || cfg.Hub.TokenFile != hubToken {
		t.Fatalf("hub token path was not resolved: %+v", cfg.Hub)
	}
	v, err := cfg.Runtime()
	if err != nil {
		t.Fatal(err)
	}
	if v.Attach == nil || v.Attach.Origin.String() != "https://cxz.example" || v.Attach.Token != strings.Repeat("h", 64) {
		t.Fatalf("attach target: %+v", v.Attach)
	}

	// The credential and everything after it cross that connection.
	cfg.Hub.Origin = "http://cxz.example"
	if _, err = cfg.Runtime(); err == nil {
		t.Fatal("a plaintext hub on a network was accepted")
	}
	cfg.Hub.Origin = "https://cxz.example"
	cfg.Hub.CAFile = own
	if _, err = cfg.Runtime(); err == nil {
		t.Fatal("a CA file with no certificate was accepted")
	}
}

func TestAnAttachedConnectionHasNoOrigin(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "token")
	far := filepath.Join(dir, "far-attach")
	for _, p := range []string{own, far} {
		if err := os.WriteFile(p, []byte(strings.Repeat("a", 64)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := Config{
		Listen: "127.0.0.1:7350", Origin: "http://127.0.0.1:7350", TokenFile: own,
		Connections: []Connection{{Name: "far", Attach: true, TokenFile: far}},
	}
	v, err := c.Runtime()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Connections) != 1 || !v.Connections[0].Attach || v.Connections[0].Target() != "attach://far" {
		t.Fatalf("%+v", v.Connections)
	}
	c.Connections[0].Origin = "https://far.example"
	if _, err = c.Runtime(); err == nil {
		t.Fatal("an attached connection with an origin was accepted")
	}
}

func TestHostChangesAreOffUnlessTheFileSaysSo(t *testing.T) {
	for body, want := range map[string]bool{`{}`: false, `{"host_changes":false}`: false, `{"host_changes":true}`: true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "web.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "token"), []byte(strings.Repeat("a", 32)), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path, false)
		if err != nil {
			t.Fatal(err)
		}
		c.Origin, c.TokenFile = "http://127.0.0.1:7350", filepath.Join(dir, "token")
		if v, err := c.Runtime(); err != nil || v.HostChanges != want {
			t.Fatalf("%s: %v %v", body, v.HostChanges, err)
		}
	}
}
