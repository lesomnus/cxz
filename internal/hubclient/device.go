package hubclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/lesomnus/payday/auth/authoidc"

	"github.com/lesomnus/cxz/internal/attach"
)

// The first three fields are the hub's public terminal registration.
// Choose a new file locally for each sign-in. A failed attempt must not
// overwrite the working credential, and a client already running must not
// start acting as a different person after another command signs in.
type deviceLogin struct {
	Issuer   string    `json:"issuer"`
	ClientID string    `json:"client_id"`
	Audience string    `json:"audience"`
	ID       uuid.UUID `json:"id"`
	state    string
}

func (d *deviceLogin) terminal() (*authoidc.Terminal, error) {
	u, err := url.Parse(d.Issuer)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.TrimSpace(d.ClientID) == "" || strings.TrimSpace(d.Audience) == "" || d.ID == uuid.Nil || d.state == "" {
		return nil, errors.New("the hub has no valid device login configuration")
	}
	// The issuer has its own trust roots. A CA given for the hub cannot
	// vouch for the issuer or the endpoints it publishes.
	return authoidc.NewTerminal(authoidc.TerminalConfig{
		Issuer: d.Issuer, ClientId: d.ClientID, Audience: d.Audience,
		File: filepath.Join(d.state, "hub-devices", d.ID.String()+".json"),
	})
}

func (d *deviceLogin) revoke(ctx context.Context) (bool, error) {
	if d == nil {
		return false, nil
	}
	terminal, err := d.terminal()
	if err != nil {
		return false, err
	}
	// A cancelled sign-in may still have left a credential on disk.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), authoidc.IssuerTimeout)
	defer cancel()
	return terminal.Logout(ctx)
}

var keyBody = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// IsAppKey recognizes a roster key before showing it to a hub. Only
// roster can say whether it is valid and was issued for this app.
func IsAppKey(key string) bool {
	rest, ok := strings.CutPrefix(key, attach.AccessTokenPrefix)
	return ok && keyBody.MatchString(rest)
}

// SignIn checks an app key or, if no key was given, asks the person at
// the terminal to approve a device code. Keep a login only if the hub
// accepts it. The issuer's ID and refresh tokens never go to the hub.
func (l Login) SignIn(ctx context.Context, state string, out io.Writer) ([]Node, error) {
	if l.Token == "" {
		var device deviceLogin
		if err := l.get(ctx, "/auth/cli", &device); err != nil {
			return nil, fmt.Errorf("read device login configuration: %w", plain(err))
		}
		device.ID, device.state = uuid.New(), state
		terminal, err := device.terminal()
		if err != nil {
			return nil, err
		}
		if err := terminal.Login(ctx, authoidc.LoginOptions{Device: true, Out: out}); err != nil {
			return nil, err
		}
		l.Device = &device
	}
	nodes, err := l.Nodes(ctx)
	if err == nil {
		var old *deviceLogin
		old, err = replace(ctx, state, l, false)
		if err == nil {
			_, _ = old.revoke(ctx)
			return nodes, nil
		}
	}
	_, _ = l.Device.revoke(ctx)
	return nil, err
}

// Logout forgets the login locally and reports whether the issuer confirmed
// revocation of the device tokens. A roster app key can be shared by scripts
// and is never revoked here.
func (l Login) Logout(ctx context.Context, state string) (bool, error) {
	old, err := replace(ctx, state, l, true)
	if err != nil {
		return false, err
	}
	return old.revoke(ctx)
}
