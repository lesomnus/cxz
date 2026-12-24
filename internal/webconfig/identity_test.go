package webconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdentitySettings(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"token": strings.Repeat("a", 64), "secret": "short\n", "empty": "\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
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
	const provider = `"issuer":"https://login.example/tenant","client_id":"cxz","client_secret_file":"secret"`
	for _, tc := range []struct{ name, identity, refused string }{
		{"absent", ``, ""},
		{"token only", `,"identity":{"state_dir":"hub"}`, ""},
		{"provider", `,"identity":{"state_dir":"hub","admins":["alice@example.com"],"oidc":{` + provider + `,"scopes":["openid","email"],"allowed_emails":["bob@example.com"],"allowed_domains":["example.com"]}}`, ""},
		{"provider only", `,"identity":{"state_dir":"hub","token_login":false,"oidc":{` + provider + `}}`, ""},
		{"loopback provider", `,"identity":{"state_dir":"hub","oidc":{"issuer":"http://127.0.0.1:5556","client_id":"cxz","client_secret_file":"secret"}}`, ""},
		{"no state directory", `,"identity":{}`, "state_dir"},
		{"nobody can sign in", `,"identity":{"state_dir":"hub","token_login":false}`, "requires oidc"},
		{"state directory of the configuration", `,"identity":{"state_dir":"."}`, "directory of its own"},
		{"unknown key", `,"identity":{"state_dir":"hub","admin":[]}`, "unknown field"},
		{"plaintext provider", `,"identity":{"state_dir":"hub","oidc":{"issuer":"http://login.example","client_id":"cxz","client_secret_file":"secret"}}`, "https"},
		{"no issuer", `,"identity":{"state_dir":"hub","oidc":{"client_id":"cxz","client_secret_file":"secret"}}`, "issuer"},
		{"no client", `,"identity":{"state_dir":"hub","oidc":{"issuer":"https://login.example","client_secret_file":"secret"}}`, "client_id"},
		{"no secret", `,"identity":{"state_dir":"hub","oidc":{"issuer":"https://login.example","client_id":"cxz"}}`, "client_secret_file"},
		{"empty secret", `,"identity":{"state_dir":"hub","oidc":{"issuer":"https://login.example","client_id":"cxz","client_secret_file":"empty"}}`, "client_secret_file"},
		{"scopes without openid", `,"identity":{"state_dir":"hub","oidc":{` + provider + `,"scopes":["email"]}}`, "openid"},
		{"admin that is no email", `,"identity":{"state_dir":"hub","admins":["alice"]}`, "email"},
		{"domain that is an email", `,"identity":{"state_dir":"hub","oidc":{` + provider + `,"allowed_domains":["@example.com"]}}`, "domain"},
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

	c, err := runtime(t, `,"identity":{"state_dir":"hub","token_login":false,"oidc":{`+provider+`}}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Runtime()
	if err != nil || v.Identity.TokenLogin || v.Identity.OIDC.ClientSecret != "short" {
		t.Fatalf("%+v %v", v.Identity, err)
	}
	if v.Identity.OIDC.AcceptUnverifiedEmail {
		t.Fatal("unverified emails are accepted unless asked")
	}
	if c, err = runtime(t, `,"identity":{"state_dir":"hub","oidc":{`+provider+`,"accept_unverified_email":true}}`); err != nil {
		t.Fatal(err)
	}
	if v, err = c.Runtime(); err != nil || !v.Identity.OIDC.AcceptUnverifiedEmail {
		t.Fatalf("accept_unverified_email was not carried: %v", err)
	}
	if c, err = runtime(t, `,"identity":{"state_dir":"hub"}`); err != nil || !c.TokenLoginEnabled() {
		t.Fatal("token login is on unless it is turned off", err)
	}
}
