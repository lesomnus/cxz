//go:build !windows

package hubclient

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/resource"
)

// signIn has somebody approve a sign-in to a hub that names is.
func (l Login) signIn(t *testing.T, is *oidctest.Issuer, as string) {
	t.Helper()
	is.SignInAs(as)
	is.ApproveAfter(1)
	a, err := l.Auth()
	if err != nil {
		t.Fatal(err)
	}
	in, err := a.SignIn.Open(t.Context(), signin.Asking{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = in.Browser(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = in.Wait(t.Context(), time.Now().Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}
}

func issuerOf(t *testing.T) *oidctest.Issuer {
	is := oidctest.New(t)
	is.UntypedAccessToken(true) // Hydra
	is.Register(oidctest.Client{Id: "cli", Audiences: []string{"urn:example:api"}})
	return is
}

func wayOf(is *oidctest.Issuer) http.Handler {
	return terminal.Way{Issuer: is.URL, ClientId: "cli", Audience: "urn:example:api"}.Handler()
}

// A client under way goes on as who it began as.
func TestAClientDoesNotBecomeSomebodyElse(t *testing.T) {
	is := issuerOf(t)
	mux := http.NewServeMux()
	mux.Handle(terminal.WayPath, wayOf(is))
	mux.HandleFunc("/c/", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "asked", http.StatusForbidden) })
	hub := httptest.NewServer(mux)
	defer hub.Close()
	login := Login{Origin: hub.URL, state: t.TempDir()}
	get := func(c resource.SessionServiceClient) error {
		_, err := c.Get(t.Context(), resource.SessionGetRequest_builder{Ref: ref("x")}.Build())
		return err
	}

	login.signIn(t, is, "alice")
	began := login.sessions(t)
	if err := get(began); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	login.signIn(t, is, "bob")
	if err := get(began); status.Code(err) != codes.Unauthenticated || !strings.Contains(err.Error(), "somebody else") {
		t.Fatal(err)
	}
	if err := get(login.sessions(t)); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}

	login.keepToken(t, token)
	began = login.sessions(t)
	if err := get(began); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	if err := login.Forget(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := get(began); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	if err := get(login.sessions(t)); status.Code(err) != codes.Unauthenticated || !strings.Contains(err.Error(), ErrNoLogin.Error()+". Run cxz auth login "+hub.URL) {
		t.Fatal(err)
	}
}

// A hub ends a stream with the token it was opened with. That is told from one
// that broke off, which the same token does not mend.
func TestAStreamOutlivesItsToken(t *testing.T) {
	is := issuerOf(t)
	mux := http.NewServeMux()
	mux.Handle(terminal.WayPath, wayOf(is))
	mux.HandleFunc("/c/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/connect+proto")
		_ = http.NewResponseController(w).Flush()
		time.Sleep(50 * time.Millisecond)
		panic(http.ErrAbortHandler)
	})
	hub := httptest.NewServer(mux)
	defer hub.Close()
	login := Login{Origin: hub.URL, state: t.TempDir()}
	ends := func() error {
		s, err := login.sessions(t).Events(t.Context(), resource.SessionEventsRequest_builder{Ref: ref("x")}.Build())
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Recv()
		return err
	}
	is.Lifetime(time.Hour)
	login.signIn(t, is, "alice")
	if err := ends(); err == nil || err == io.EOF || pderr.ReasonOf(err) != "" {
		t.Fatal(err)
	}
	is.Lifetime(30 * time.Second) // within what is renewed at each call
	login.signIn(t, is, "alice")
	if err := ends(); pderr.ReasonOf(err) != pderr.CredentialExpired {
		t.Fatal(err)
	}
}

// The reason a hub gives reaches whoever asks who a credential is.
func TestWhoACredentialIs(t *testing.T) {
	var answer http.HandlerFunc
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != statusPath || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error(r.URL.Path, "was asked")
		}
		answer(w, r)
	}))
	defer hub.Close()
	login := signedIn(t, hub.URL, "")
	who := func() (string, error) {
		a, err := login.Auth()
		if err != nil {
			t.Fatal(err)
		}
		return a.Who(t.Context(), a.Credentials())
	}
	for says, v := range map[string]map[string]string{
		"a@example.com": {"id": "1", "name": "A", "email": "a@example.com"},
		"A":             {"id": "1", "name": "A"},
		"1":             {"id": "1"},
	} {
		answer = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		if got, err := who(); err != nil || got != says+" at "+login.Host() {
			t.Error(got, err)
		}
	}
	refuse := func(code int, reason string) {
		answer = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(attach.ReasonHeader, reason)
			http.Error(w, "no", code)
		}
	}
	refuse(http.StatusUnauthorized, "payday/UNKNOWN_TOKEN")
	if _, err := who(); pderr.ReasonOf(err) != pderr.UnknownToken || strings.Contains(err.Error(), "auth login") {
		t.Error(err)
	}
	refuse(http.StatusForbidden, "payday/METHOD_NOT_GRANTED")
	if _, err := who(); pderr.ReasonOf(err) != pderr.MethodNotGranted {
		t.Error(err)
	}
}

// A CA given for the hub vouches for nobody else.
func TestTheHubsCAIsForTheHubAlone(t *testing.T) {
	elsewhere := httptest.NewTLSServer(http.NotFoundHandler())
	defer elsewhere.Close()
	hub := httptest.NewTLSServer(terminal.Way{Issuer: elsewhere.URL, ClientId: "cli", Audience: "urn:example:api"}.Handler())
	defer hub.Close()
	login := Login{Origin: hub.URL, state: t.TempDir()}
	open := func() error {
		a, err := login.Auth()
		if err != nil {
			t.Fatal(err)
		}
		in, err := a.SignIn.Open(t.Context(), signin.Asking{})
		if err == nil {
			_, err = in.Browser(t.Context())
		}
		return err
	}
	if err := open(); !errors.Is(err, attach.ErrHubUntrusted) {
		t.Fatal(err)
	}
	// httptest has one certificate for all of its servers.
	login.CAFile = caOf(t, hub)
	if err := open(); err == nil || errors.Is(err, attach.ErrHubUntrusted) || !strings.Contains(err.Error(), "certificate") {
		t.Fatal("the issuer was trusted by the hub's CA:", err)
	}
}
