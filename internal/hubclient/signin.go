package hubclient

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/signin"
	"google.golang.org/grpc/credentials"

	"github.com/lesomnus/cxz/internal/attach"
)

// Auth is how a person signs in to the hub. No variable is read for a token: a
// client is signed in to several hubs at once, and a variable would not say
// whose it is.
func (l Login) Auth() (*authcmd.Auth, error) {
	hub, err := l.transport()
	if err != nil {
		return nil, err
	}
	directory := l.directory()
	in, err := signin.New(signin.Config{Server: l.Origin, File: filepath.Join(directory, "sign-in.json"), Http: &http.Client{Transport: &roads{hub: hub, host: l.Host()}}})
	if err != nil {
		return nil, err
	}
	return &authcmd.Auth{SignIn: in, TokenFile: filepath.Join(directory, "token"), Who: l.who}, nil
}

// roads takes what is for the hub over the hub's own connections, and the rest
// over the usual ones. The issuer has its own trust roots: a CA given for the
// hub cannot vouch for it or for the endpoints it publishes.
type roads struct {
	hub  *http.Transport
	host string
}

func (t *roads) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == t.host {
		return t.hub.RoundTrip(r)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (l Login) transport() (*http.Transport, error) {
	origin, err := url.Parse(l.Origin)
	if err != nil {
		return nil, errors.New("hub origin is not a URL")
	}
	if err = attach.ValidateOrigin(origin); err != nil {
		return nil, err
	}
	verify, err := attach.VerifyWith(l.CAFile)
	if err != nil {
		return nil, err
	}
	return attach.Target{Origin: origin, TLS: verify}.Transport(), nil
}

// SignedIn reports that there is something to ask the hub with. The hub is not
// asked whether it is still good.
func (l Login) SignedIn() bool {
	a, err := l.Auth()
	if err != nil {
		return false
	}
	switch from, err := a.Login().Source(); {
	case err != nil:
		return false
	case from == pdcmd.SourceSignIn:
		_, err = a.SignIn.State()
		return err == nil
	default:
		return from != pdcmd.SourceNone
	}
}

// who is what the hub calls whoever a credential is.
func (l Login) who(ctx context.Context, cred credentials.PerRPCCredentials) (string, error) {
	var v struct{ ID, Email, Name string }
	err := l.getAs(ctx, func(ctx context.Context) (string, error) {
		md, err := cred.GetRequestMetadata(ctx)
		return strings.TrimPrefix(md[auth.Header], auth.BearerScheme+" "), err
	}, "/auth/status", &v)
	if errors.Is(err, attach.ErrHubUntrusted) {
		return "", err
	}
	if err != nil {
		return "", asStatus(err)
	}
	return cmp.Or(v.Email, v.Name, v.ID) + " at " + l.Host(), nil
}

// bearer is the token a request is sent with.
type bearer func(context.Context) (string, error)

// errSomebodyElse is a sign-in that is no longer the one a client began with.
var errSomebodyElse = errors.New("somebody else has signed in to the hub since this began; start it again to go on as them")

// credential is the login's for as long as one client lives: a sign-in is
// renewed, but a client under way does not become somebody else because another
// command signed them in.
func (l Login) credential() (bearer, error) {
	a, err := l.Auth()
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var from pdcmd.Source
	var kept, subject string
	return func(ctx context.Context) (string, error) {
		if token, err := func() (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if from == pdcmd.SourceNone {
				source, err := a.Login().Source()
				if err == nil && source == pdcmd.SourceToken {
					kept, err = a.Login().Token(ctx)
				}
				if err != nil {
					return "", err
				}
				from = source
			}
			return kept, nil
		}(); err != nil || token != "" {
			return token, err
		}

		value, err := a.SignIn.Token(ctx)
		if err != nil {
			return "", err
		}
		st, err := a.SignIn.State()
		if err != nil {
			return "", err
		}
		mu.Lock()
		defer mu.Unlock()
		if subject = cmp.Or(subject, st.Subject); subject != st.Subject {
			return "", errSomebodyElse
		}
		return value, nil
	}, nil
}
