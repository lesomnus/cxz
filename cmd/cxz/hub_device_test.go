package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/xli/xlitest"
)

// Exercise the CLI against a signing issuer, including the next invocation
// after an access token has entered its refresh window.
func TestHubDeviceLogin(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	state := t.TempDir()
	issuer := oidctest.New(t)
	issuer.UntypedAccessToken(true) // Hydra
	issuer.Register(oidctest.Client{Id: "cxz-cli", Audiences: []string{"urn:cxz:api"}})
	issuer.ApproveAfter(1)
	issuer.Lifetime(30 * time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(ctx, issuer.URL)
	if err != nil {
		t.Fatal(err)
	}
	api := provider.Verifier(&oidc.Config{ClientID: "urn:cxz:api"})
	sent := make(chan string, 3)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/cli":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
				t.Error("expected public configuration request")
			}
			fmt.Fprintf(w, `{"issuer":%q,"client_id":"cxz-cli","audience":"urn:cxz:api"}`, issuer.URL)
		case "/hub/nodes":
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if _, err := api.Verify(r.Context(), token); err != nil {
				t.Error("the hub did not receive an access token for its API")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			sent <- token
			fmt.Fprint(w, `{"nodes":[{"name":"box","state":"attached"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer hub.Close()

	run := func(args ...string) xlitest.Result {
		t.Helper()
		r := (&xlitest.Harness{Cmd: newRoot(state), Ctx: ctx, Stdin: "rt_not_for_device_login\n"}).Run(t, append([]string{"hub"}, args...)...)
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		return r
	}
	login := run("login", "--device", hub.URL)
	if !strings.Contains(login.Stderr, issuer.URL) || !strings.Contains(login.Stdout, "/box") {
		t.Fatal("expected a verification URI and the node's target")
	}
	asks := issuer.DeviceAuthorizations()
	if len(asks) != 1 || asks[0].Get("audience") != "urn:cxz:api" || asks[0].Get("client_id") != "cxz-cli" || !strings.Contains(asks[0].Get("scope"), "offline_access") {
		t.Fatal("the terminal did not request the hub audience and a renewable login")
	}
	issuer.Lifetime(time.Hour)
	nodes := run("nodes")
	if len(sent) != 2 {
		t.Fatal("expected two requests to the hub")
	}
	first, next := <-sent, <-sent
	if first == next || !strings.Contains(nodes.Stdout, "box") {
		t.Fatal("the next command did not renew and use the login")
	}
	files, err := filepath.Glob(filepath.Join(state, "hub-devices", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	var stored struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		ID      string `json:"id_token"`
	}
	b, err := os.ReadFile(files[0])
	if err != nil || json.Unmarshal(b, &stored) != nil || stored.Access != next || stored.ID == "" || !issuer.Live(stored.Refresh) {
		t.Fatal("the renewed login was not saved")
	}
	index, err := os.ReadFile(filepath.Join(state, "hub-logins.json"))
	if err != nil {
		t.Fatal(err)
	}
	logout := run("logout")
	displayed := login.Stdout + login.Stderr + nodes.Stdout + nodes.Stderr + logout.Stdout + logout.Stderr + string(index)
	for _, secret := range []string{first, next, stored.Refresh, stored.ID, issuer.TokenRequests()[0].Form.Get("device_code")} {
		if secret == "" || strings.Contains(displayed, secret) {
			t.Fatal("a login secret escaped the device file")
		}
	}
	if _, err := os.Stat(files[0]); !os.IsNotExist(err) || !issuer.Revoked(next) || issuer.Live(stored.Refresh) {
		t.Fatal("logout did not forget and revoke the device tokens")
	}
}
