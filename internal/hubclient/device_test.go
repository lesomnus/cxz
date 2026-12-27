package hubclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
)

func TestDeviceSignInRefusals(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a redirect was followed")
	}))
	defer elsewhere.Close()
	issuer := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer issuer.Close()
	for _, tc := range []struct{ name, iss, aud string }{
		{"hub redirect", "", "api"},
		{"issuer redirect", issuer.URL, "api"},
		{"plaintext", "http://example.com/", "api"},
		{"no audience", issuer.URL, ""},
		{"userinfo", "https://user:secret@example.com", "api"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/auth/cli" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected private request")
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.iss == "" {
					http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
					return
				}
				fmt.Fprintf(w, `{"issuer":%q,"client_id":"cli","audience":%q}`, tc.iss, tc.aud)
			}))
			defer hub.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			state := t.TempDir()
			_, err := (Login{Origin: hub.URL}).SignIn(ctx, state, io.Discard)
			if err == nil || strings.Contains(err.Error(), "secret") || ctx.Err() != nil {
				t.Fatal("expected a safe refusal")
			}
			if _, err := os.Stat(filepath.Join(state, loginsName)); !os.IsNotExist(err) {
				t.Fatal("a refused login was kept")
			}
		})
	}
}

func TestRejectedDeviceLoginDoesNotReplaceTheWorkingKey(t *testing.T) {
	state := t.TempDir()
	is := oidctest.New(t)
	is.Register(oidctest.Client{Id: "cli"})
	is.ApproveAfter(1)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/cli":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"issuer":%q,"client_id":"cli","audience":"api"}`, is.URL)
		case "/hub/nodes":
			if r.Header.Get("Authorization") != "Bearer rt_saved" {
				http.Error(w, r.Header.Get("Authorization"), http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"nodes":[]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer hub.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	original := Login{Origin: hub.URL, Token: "rt_saved"}
	if _, err := original.SignIn(ctx, state, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err := (Login{Origin: hub.URL}).SignIn(ctx, state, &out)
	if err == nil || strings.Contains(err.Error()+out.String(), "Bearer ") || len(is.Revocations()) != 2 {
		t.Fatal("expected rejection and revocation without echoing the bearer")
	}
	if files, err := filepath.Glob(filepath.Join(state, "hub-devices", "*.json")); err != nil || len(files) != 0 {
		t.Fatal("unused credentials were kept")
	}
	kept, err := Find(state, original.Host())
	if err != nil || kept != original {
		t.Fatal("the original login was lost")
	}
}
