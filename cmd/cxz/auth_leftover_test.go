//go:build !windows

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/xli/xlitest"

	"github.com/lesomnus/cxz/internal/attach"
)

const (
	leftoverID  = "3f0c5a52-9a53-4d8e-8f0c-0b1e52d9c111"
	leftoverKey = attach.AccessTokenPrefix + "left-by-an-older-cxz"
)

// leftBehind is a client state directory as cxz v0.2 left it: a device sign-in
// and a key for the hub, and a key for another that nobody signs in to.
func leftBehind(t *testing.T, f *joinFixture, issuer string) (state, file string) {
	t.Helper()
	state = t.TempDir()
	file = filepath.Join(state, "hub-devices", leftoverID+".json")
	terminal, err := authoidc.NewTerminal(authoidc.TerminalConfig{Issuer: f.issuer.URL, ClientId: "cxz-cli", Audience: "urn:example:cxz:api", File: file})
	if err != nil {
		t.Fatal(err)
	}
	f.issuer.ApproveAfter(1)
	if err = terminal.Login(t.Context(), authoidc.LoginOptions{Device: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	f.issuer.ApproveAfter(0)
	b, err := json.Marshal(map[string]any{"hubs": []any{
		map[string]any{"origin": f.origin, "token": leftoverKey, "device": map[string]any{"issuer": issuer, "client_id": "cxz-cli", "audience": "urn:example:cxz:api", "id": leftoverID}},
		map[string]any{"origin": "https://other.example", "token": leftoverKey + "-there"},
	}})
	if err == nil {
		err = os.WriteFile(filepath.Join(state, "hub-logins.json"), b, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	return state, file
}

func TestWhatAnOlderVersionKept(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	f := newRosterJoinFixture(t)
	_, key := f.accessToken(t)
	const revoked, unrevoked, keyGone = "Revoked and removed the sign-in an older cxz kept for ", "It was not revoked, since ", "Removed the app key an older cxz kept for "
	for _, tc := range []struct {
		name, stdin string
		issuer      string
		garbled     bool
		args        []string
		code        int
		removed     bool
		says        []string
	}{
		{name: "signed in", stdin: key, args: []string{"login", "--with-token", f.origin}, removed: true, says: []string{revoked, keyGone}},
		{name: "signed out", args: []string{"logout", f.origin}, removed: true, says: []string{revoked, keyGone}},
		{name: "another issuer", issuer: "https://issuer.example", args: []string{"logout", f.origin}, removed: true, says: []string{unrevoked + "the hub does not name its issuer now", keyGone}},
		{name: "unreadable", garbled: true, stdin: key, args: []string{"login", "--with-token", f.origin}, removed: true, says: []string{unrevoked + "it could not be read", keyGone}},
		{name: "refused", stdin: attach.AccessTokenPrefix + "wrong", args: []string{"login", "--with-token", f.origin}, code: 4},
		{name: "begun", args: []string{"login", "--no-wait", f.origin}},
		{name: "pending", args: []string{"login", "--wait", "1", f.origin}, code: unanswered},
		{name: "asked about", args: []string{"status", "--json", f.origin}, code: 4, says: []string{"Ignoring what an older cxz kept", "cxz auth logout " + f.origin}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.issuer == "" {
				tc.issuer = f.issuer.URL
			}
			state, file := leftBehind(t, f, tc.issuer)
			if tc.garbled {
				if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := len(f.issuer.Revocations())
			r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: tc.stdin}).Run(t, append([]string{"auth"}, tc.args...)...)
			code := 0
			if exit, ok := r.Err.(*exitError); ok {
				code = exit.code
			}
			if code != tc.code || strings.Contains(r.Stdout+r.Stderr, leftoverKey) || strings.Contains(r.Stdout, "older") {
				t.Fatal(code, r)
			}
			for _, v := range tc.says {
				if strings.Count(r.Stderr, v) != 1 {
					t.Errorf("%q is not said once: %s", v, r.Stderr)
				}
			}
			if len(tc.says) == 0 && strings.Contains(r.Stderr, "older") {
				t.Error(r.Stderr)
			}
			if ended := len(f.issuer.Revocations()) > before; ended != (len(tc.says) > 0 && tc.says[0] == revoked) {
				t.Error("told the issuer:", ended)
			}
			_, err := os.Stat(file)
			index, _ := os.ReadFile(filepath.Join(state, "hub-logins.json"))
			if os.IsNotExist(err) != tc.removed || strings.Contains(string(index), leftoverKey+`"`) == tc.removed || strings.Contains(string(index), leftoverID) == tc.removed {
				t.Errorf("removed is not %v: %v, %s", tc.removed, err, index)
			}
			if left, _ := os.ReadDir(filepath.Dir(file)); tc.removed && len(left) != 0 {
				t.Error(left)
			}
			// Nobody asked about the other hub.
			if !strings.Contains(string(index), leftoverKey+"-there") {
				t.Errorf("another hub's is gone: %s", index)
			}
		})
	}
}
