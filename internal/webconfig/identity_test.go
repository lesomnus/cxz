package webconfig

import (
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdentitySettings(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"token": strings.Repeat("a", 64), "secret": "short\n", "roster-key": "rk_example", "empty": "\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.Mkdir(filepath.Join(dir, "certs"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ca.pem", "certs/ca.pem"} {
		if err := os.WriteFile(filepath.Join(dir, name), ca, 0600); err != nil {
			t.Fatal(err)
		}
	}
	runtime := func(t *testing.T, identity string) (Config, error) {
		t.Helper()
		path := filepath.Join(dir, "web.json")
		if err := os.WriteFile(path, []byte(`{"origin":"http://127.0.0.1:7350","access_token_file":"token"`+identity+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(path, false)
		if err != nil {
			return c, err
		}
		_, err = c.Runtime()
		return c, err
	}
	const directory = `"roster":{"address":"roster.example:443","key_file":"roster-key","tenant":"acme"}`
	const provider = `"issuer":"https://login.example/tenant","client_id":"cxz","client_secret_file":"secret"`
	for _, tc := range []struct{ name, identity, refused string }{
		{"absent", ``, ""},
		{"token only", `,"identity":{"state_dir":"hub"}`, ""},
		{"provider", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{` + provider + `,"scopes":["openid","email"]}}`, ""},
		{"provider only", `,"identity":{"state_dir":"hub","token_login":false,` + directory + `,"oidc":{` + provider + `}}`, ""},
		{"loopback provider", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{"issuer":"http://127.0.0.1:5556","client_id":"cxz","client_secret_file":"secret"}}`, ""},
		{"no state directory", `,"identity":{}`, "state_dir"},
		{"nobody can sign in", `,"identity":{"state_dir":"hub","token_login":false}`, "requires oidc"},
		{"state directory of the configuration", `,"identity":{"state_dir":"."}`, "directory of its own"},
		{"unknown key", `,"identity":{"state_dir":"hub","admin":[]}`, "unknown field"},
		{"plaintext provider", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{"issuer":"http://login.example","client_id":"cxz","client_secret_file":"secret"}}`, "https"},
		{"no issuer", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{"client_id":"cxz","client_secret_file":"secret"}}`, "issuer"},
		{"no client", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{"issuer":"https://login.example","client_secret_file":"secret"}}`, "client_id"},
		{"no secret", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{"issuer":"https://login.example","client_id":"cxz"}}`, "client_secret_file"},
		{"empty secret", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{"issuer":"https://login.example","client_id":"cxz","client_secret_file":"empty"}}`, "client_secret_file"},
		{"private CA", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{` + provider + `,"ca_file":"ca.pem"}}`, ""},
		{"missing CA", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{` + provider + `,"ca_file":"absent.pem"}}`, "ca_file"},
		{"CA that is no certificate", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{` + provider + `,"ca_file":"secret"}}`, "no PEM certificate"},
		{"CA in the state directory", `,"identity":{"state_dir":"certs",` + directory + `,"oidc":{` + provider + `,"ca_file":"certs/ca.pem"}}`, "directory of its own"},
		{"scopes without openid", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{` + provider + `,"scopes":["email"]}}`, "openid"},
		{"reject email policy", `,"identity":{"state_dir":"hub","admins":["alice"]}`, "unknown field"},
		{"no roster", `,"identity":{"state_dir":"hub","oidc":{` + provider + `}}`, "oidc and roster"},
		{"no app key", `,"identity":{"state_dir":"hub","roster":{"address":"roster.example:443"},"oidc":{` + provider + `}}`, "key_file"},
		{"insecure", `,"identity":{"state_dir":"hub","roster":{"address":"roster.example:443","insecure":true,"key_file":"roster-key","tenant":"test"},"oidc":{` + provider + `}}`, "loopback"},
		{"domain that is an email", `,"identity":{"state_dir":"hub",` + directory + `,"oidc":{` + provider + `,"allowed_domains":["@example.com"]}}`, "domain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := runtime(t, tc.identity)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("got %v, want %q", err, tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.Identity != nil && c.Identity.StateDir != filepath.Join(dir, "hub") {
				t.Fatal("state_dir was not resolved:", c.Identity.StateDir)
			}
		})
	}

	t.Run("roots", func(t *testing.T) {
		c, err := runtime(t, `,"identity":{"state_dir":"hub",`+directory+`,"oidc":{`+provider+`,"ca_file":"ca.pem"}}`)
		if err != nil {
			t.Fatal(err)
		}
		v, err := c.Runtime()
		if err != nil {
			t.Fatal(err)
		}
		want, err := x509.SystemCertPool()
		if err != nil {
			t.Fatal(err)
		}
		want.AppendCertsFromPEM(ca)
		if v.Identity.OIDC.RootCAs == nil || !v.Identity.OIDC.RootCAs.Equal(want) {
			t.Fatal("the CA was not added to the system's")
		}
	})

	c, err := runtime(t, `,"identity":{"state_dir":"hub","token_login":false,`+directory+`,"oidc":{`+provider+`}}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Runtime()
	if err != nil || v.Identity.TokenLogin || v.Identity.OIDC.ClientSecret != "short" {
		t.Fatalf("%+v %v", v.Identity, err)
	}
	if v.Identity.OIDC.RootCAs != nil {
		t.Fatal("roots without a ca_file")
	}
	if r := v.Identity.Roster; r == nil || r.Key != "rk_example" || r.Tenant != "acme" || r.Address != "roster.example:443" {
		t.Fatal("roster credentials not resolved")
	}
	if c, err = runtime(t, `,"identity":{"state_dir":"hub"}`); err != nil || !c.TokenLoginEnabled() {
		t.Fatal("token login is on unless it is turned off", err)
	}
}
