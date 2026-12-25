package webui

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	"github.com/lesomnus/cxz/internal/hubstore"
)

const (
	oidcLoginPath    = "/auth/oidc/login"
	oidcCallbackPath = "/auth/oidc/callback"
	// oidcCookieName holds one sign-in while the browser is at the provider.
	// Unlike the session's cookie it is SameSite=Lax: the provider sends the
	// browser back from another site, and a Strict cookie would not come along.
	oidcCookieName = "__Host-cxz-oidc"
	oidcLifetime   = 10 * time.Minute
	// oidcRetry is how long a provider that did not answer is left alone, so
	// that anybody opening the login page does not become a request to it.
	oidcRetry = time.Second
)

// oidcLogin is the relying party: it sends a browser to the provider and reads
// what comes back. Whose session follows is [browserAuth.oidcCallback]'s.
type oidcLogin struct {
	config   OIDC
	redirect string
	client   *http.Client
	// seal is keyed at startup, so a sign-in that spans a restart starts over.
	seal cipher.AEAD

	asking   singleflight.Group
	mu       sync.Mutex
	provider *oidc.Provider
	failed   error
	failedAt time.Time
}

func newOIDCLogin(c OIDC, origin string) (*oidcLogin, error) {
	if len(c.Scopes) == 0 {
		c.Scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	client := hubClient()
	next := http.DefaultTransport
	if c.RootCAs != nil {
		// Otherwise as the default, whose proxy settings apply here too.
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: c.RootCAs, MinVersion: tls.VersionTLS12}
		next = transport
	}
	client.Transport = providerTransport{next}
	return &oidcLogin{config: c, redirect: origin + oidcCallbackPath, client: client, seal: seal}, nil
}

// providerTransport refuses to send anything in the clear. Most of what is
// called is what discovery published rather than what was configured, and the
// client's secret goes there.
type providerTransport struct{ next http.RoundTripper }

func (t providerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !carriesSecrets(r.URL) {
		return nil, fmt.Errorf("provider endpoint %s does not use https", r.URL.Redacted())
	}
	return t.next.RoundTrip(r)
}

// discover asks the provider about itself the first time somebody signs in, and
// again until it answers: a hub starts, and serves whoever is not signing in,
// whether or not its provider is up.
func (o *oidcLogin) discover(ctx context.Context) (*oidc.Provider, error) {
	o.mu.Lock()
	provider, err := o.provider, o.failed
	if err != nil && time.Since(o.failedAt) >= oidcRetry {
		err = nil
	}
	o.mu.Unlock()
	if provider != nil || err != nil {
		return provider, err
	}
	// Its own time limit, not the request's: others may be waiting for it.
	answer := o.asking.DoChan("", func() (any, error) {
		provider, err := oidc.NewProvider(oidc.ClientContext(context.Background(), o.client), o.config.Issuer)
		if err == nil {
			var u *url.URL
			if u, err = url.Parse(provider.Endpoint().AuthURL); err == nil && !carriesSecrets(u) {
				err = errors.New("the provider's authorization endpoint does not use https")
			}
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		if err != nil {
			log.Printf("cxz web: OIDC discovery: %q", err)
			o.failed, o.failedAt = err, time.Now()
			return nil, err
		}
		o.provider, o.failed = provider, nil
		return provider, nil
	})
	select {
	case v := <-answer:
		if v.Err != nil {
			return nil, v.Err
		}
		return v.Val.(*oidc.Provider), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (o *oidcLogin) oauth(p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{ClientID: o.config.ClientID, ClientSecret: o.config.ClientSecret, Endpoint: p.Endpoint(), RedirectURL: o.redirect, Scopes: o.config.Scopes}
}

// oidcFlow is one sign-in on its way through the provider.
type oidcFlow struct {
	State, Nonce, Verifier, Return string
	Expires                        time.Time
}

func (o *oidcLogin) login(w http.ResponseWriter, r *http.Request) {
	provider, err := o.discover(r.Context())
	if err != nil {
		w.Header().Set("Retry-After", "5")
		signInRefused(w, http.StatusServiceUnavailable, "The identity provider cannot be reached. Try again shortly.")
		return
	}
	flow := oidcFlow{State: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier(), Return: returnPath(r.URL.Query().Get("return")), Expires: time.Now().Add(oidcLifetime)}
	plain, err := json.Marshal(flow)
	if err != nil {
		signInRefused(w, http.StatusInternalServerError, "sign-in unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oidcCookieName, Value: base64.RawURLEncoding.EncodeToString(o.seal.Seal(nil, nil, plain, []byte(oidcCookieName))), Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(oidcLifetime.Seconds())})
	http.Redirect(w, r, o.oauth(provider).AuthCodeURL(flow.State, oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier)), http.StatusFound)
}

// flow reads the sign-in this browser began, if it is the one the provider is
// answering.
func (o *oidcLogin) flow(r *http.Request) (oidcFlow, bool) {
	var flow oidcFlow
	c, err := r.Cookie(oidcCookieName)
	if err != nil {
		return flow, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return flow, false
	}
	plain, err := o.seal.Open(nil, nil, sealed, []byte(oidcCookieName))
	if err != nil || json.Unmarshal(plain, &flow) != nil {
		return flow, false
	}
	return flow, time.Now().Before(flow.Expires) && subtle.ConstantTimeCompare([]byte(flow.State), []byte(r.URL.Query().Get("state"))) == 1
}

// refusal is a sign-in that ends in a page rather than a session.
type refusal struct {
	status  int
	message string
	cause   error
}

// refusalPage needs nothing but itself, so it is within the gateway's
// Content-Security-Policy whatever that allows.
var refusalPage = template.Must(template.New("refusal").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<meta name="color-scheme" content="light dark">
<title>cxz</title>
</head>
<body>
<h1>Not signed in</h1>
<p>{{.}}</p>
<p><a href="/">Back to sign in</a></p>
</body>
</html>
`))

// signInRefused answers a navigation, so it leaves a way back. The message is
// always the hub's own words: what the provider or the address said goes to the
// log at most.
func signInRefused(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = refusalPage.Execute(w, message)
}

// finish exchanges the code and verifies who the provider says this is. When it
// is verified and refused nevertheless, both are answered.
func (o *oidcLogin) finish(r *http.Request, flow oidcFlow) (hubstore.SignIn, *refusal) {
	var none hubstore.SignIn
	q := r.URL.Query()
	if q.Get("error") != "" {
		return none, &refusal{http.StatusForbidden, "The identity provider refused the sign-in.", errors.New(q.Get("error"))}
	}
	provider, err := o.discover(r.Context())
	if err != nil {
		return none, &refusal{http.StatusServiceUnavailable, "The identity provider cannot be reached. Try again shortly.", err}
	}
	ctx := oidc.ClientContext(r.Context(), o.client)
	token, err := o.oauth(provider).Exchange(ctx, q.Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		return none, &refusal{http.StatusBadGateway, "The identity provider did not complete the sign-in.", err}
	}
	invalid := func(err error) (hubstore.SignIn, *refusal) {
		return none, &refusal{http.StatusUnauthorized, "The identity provider's answer is not valid for this hub.", err}
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		return invalid(errors.New("no ID token"))
	}
	id, err := provider.Verifier(&oidc.Config{ClientID: o.config.ClientID}).Verify(ctx, raw)
	if err != nil {
		return invalid(err)
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(flow.Nonce)) != 1 {
		return invalid(errors.New("nonce mismatch"))
	}
	var claims struct {
		Email    string `json:"email"`
		Verified any    `json:"email_verified"`
		Name     string `json:"name"`
		Party    string `json:"azp"`
	}
	if err = id.Claims(&claims); err != nil {
		return invalid(err)
	}
	// A token for several audiences names the one it was issued to.
	if claims.Party != o.config.ClientID && (claims.Party != "" || len(id.Audience) > 1) {
		return invalid(errors.New("issued to another party"))
	}
	if id.Subject == "" {
		return invalid(errors.New("no subject"))
	}
	// Some providers write the claim as a string.
	verified := hubstore.EmailUnverified
	switch v := claims.Verified; v {
	case true, "true":
		verified = hubstore.EmailVerified
	case nil:
		verified = hubstore.EmailUnstated
	}
	return hubstore.SignIn{Issuer: id.Issuer, Subject: id.Subject, Email: claims.Email, Name: claims.Name, EmailVerified: verified}, o.refuses(claims.Email, verified)
}

// refuses is what a sign-in has to pass besides its ID token being valid. It
// goes by two claims alone, so that it can also be asked of somebody who is not
// signing in; see [members.refuses]. Those of whom it is not known whether their
// address was verified passed when it was.
func (o *oidcLogin) refuses(email string, verified hubstore.Verification) *refusal {
	// Rights go by email, and a provider that is silent about it may pass on an
	// address nobody proved.
	switch {
	case verified == hubstore.EmailUnverified:
		return &refusal{http.StatusForbidden, "Your email address is not verified by the identity provider.", errors.New("email_verified is not true")}
	case verified == hubstore.EmailUnstated && !o.config.AcceptUnverifiedEmail:
		return &refusal{http.StatusForbidden, "The identity provider did not state that your email address is verified.", errors.New("no email_verified claim; identity.oidc.accept_unverified_email accepts this provider's addresses without it")}
	case !o.admits(email):
		return &refusal{http.StatusForbidden, "This account may not sign in to this hub.", errors.New("not in allowed_emails or allowed_domains")}
	}
	return nil
}

// issues reports an issuer whose ID tokens are taken here. Google's may leave
// out the scheme, which go-oidc accepts of it alone.
func (o *oidcLogin) issues(issuer string) bool {
	return issuer == o.config.Issuer || (o.config.Issuer == "https://accounts.google.com" && issuer == "accounts.google.com")
}

func (o *oidcLogin) admits(email string) bool {
	if len(o.config.AllowedEmails)+len(o.config.AllowedDomains) == 0 {
		return true
	}
	if listed(o.config.AllowedEmails, email) {
		return true
	}
	at := strings.LastIndexByte(email, '@')
	return at > 0 && listed(o.config.AllowedDomains, email[at+1:])
}

// listed compares emails and domains without regard to case. No email is on no
// list.
func listed(list []string, v string) bool {
	return v != "" && slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, v) })
}

func (a *browserAuth) oidcCallback(w http.ResponseWriter, r *http.Request) {
	o := a.members.oidc
	http.SetCookie(w, &http.Cookie{Name: oidcCookieName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	flow, ok := o.flow(r)
	if !ok {
		signInRefused(w, http.StatusBadRequest, "This sign-in has expired or was not started in this browser. Start again from the hub.")
		return
	}
	claim, refused := o.finish(r, flow)
	if refused != nil {
		log.Printf("cxz web: OIDC sign-in: %q", refused.cause)
		if claim.Subject != "" {
			a.turnAway(r, claim)
		}
		signInRefused(w, refused.status, refused.message)
		return
	}
	claim.Admin = a.members.administers(hubstore.User{Issuer: claim.Issuer, Email: claim.Email})
	if _, refused = a.signIn(w, r, claim); refused != nil {
		signInRefused(w, refused.status, refused.message)
		return
	}
	// The browser is still on a navigation another site began, so it does not
	// send the Strict session cookie to where this leads. That is always a page
	// of the UI, which needs none; what the page then asks for does carry it.
	http.Redirect(w, r, flow.Return, http.StatusSeeOther)
}

// returnPath is where a sign-in may lead: a page of the UI on this origin, or
// its root.
func returnPath(v string) string {
	if len(v) > 1024 || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.Contains(v, `\`) ||
		strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "/"
	}
	u, err := url.Parse(v)
	if err != nil || u.IsAbs() || u.Host != "" || !clientNavigation(u.Path) {
		return "/"
	}
	return (&url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}).String()
}
