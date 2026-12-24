package webconfig

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/webui"
)

// Identity makes the gateway a hub of several people, each with their own
// sign-in. It is unrelated to [Hub], which is a gateway this one attaches to.
type Identity struct {
	// StateDir is a directory of the hub's own, which it writes to.
	StateDir string `json:"state_dir"`
	// TokenLogin keeps the access token as an administrator's way in. Absent
	// is true.
	TokenLogin *bool `json:"token_login,omitempty"`
	// Admins are emails, as the provider states them.
	Admins []string `json:"admins,omitempty"`
	OIDC   *OIDC    `json:"oidc,omitempty"`
}

type OIDC struct {
	Issuer           string   `json:"issuer"`
	ClientID         string   `json:"client_id"`
	ClientSecretFile string   `json:"client_secret_file"`
	Scopes           []string `json:"scopes,omitempty"`
	AllowedEmails    []string `json:"allowed_emails,omitempty"`
	AllowedDomains   []string `json:"allowed_domains,omitempty"`
	// AcceptUnverifiedEmail is for a provider that sends no email_verified and
	// whose directory the operator controls.
	AcceptUnverifiedEmail bool `json:"accept_unverified_email,omitempty"`
}

// Where an installed gateway finds its identity settings, the directory it may
// write to, and the provider's client secret.
const (
	IdentityPath         = "/web/identity.json"
	IdentityStateDir     = "/web/hub"
	OIDCClientSecretPath = "/web/oidc-client-secret"
)

// TokenLoginEnabled reports whether the access token signs anybody in.
func (c Config) TokenLoginEnabled() bool {
	return c.Identity == nil || c.Identity.TokenLogin == nil || *c.Identity.TokenLogin
}

func (v *Identity) paths() []*string {
	if v == nil {
		return nil
	}
	out := []*string{&v.StateDir}
	if v.OIDC != nil {
		out = append(out, &v.OIDC.ClientSecretFile)
	}
	return out
}

func (c Config) identity() (*webui.Identity, error) {
	v := c.Identity
	if v == nil {
		return nil, nil
	}
	out := &webui.Identity{StateDir: v.StateDir, TokenLogin: c.TokenLoginEnabled(), Admins: v.Admins}
	if o := v.OIDC; o != nil {
		secret, err := readSecret(o.ClientSecretFile)
		if err != nil {
			return nil, fmt.Errorf("identity oidc client_secret_file: %w", err)
		}
		out.OIDC = &webui.OIDC{Issuer: o.Issuer, ClientID: o.ClientID, ClientSecret: secret, Scopes: o.Scopes, AllowedEmails: o.AllowedEmails, AllowedDomains: o.AllowedDomains, AcceptUnverifiedEmail: o.AcceptUnverifiedEmail}
	}
	return out, nil
}

// readSecret reads a secret whose shape is the provider's to choose, unlike a
// token cxz made.
func readSecret(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("required")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(string(b))
	if secret == "" || len(b) > 4096 || strings.ContainsAny(secret, "\r\n\x00") {
		return "", fmt.Errorf("must contain one secret of at most 4096 bytes")
	}
	return secret, nil
}

// Contains reports whether path is dir or is inside it.
func Contains(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// LoadIdentity reads what [WriteIdentity] wrote.
func LoadIdentity(path string) (*Identity, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var v Identity
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err = d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &v, nil
}

// WriteIdentity writes the settings the container will read, with its paths in
// place of the host's, as [WriteConnections] does for connections. It returns
// the host path to mount at [IdentityPath], or "" without an identity.
func WriteIdentity(root string, v *Identity) (string, error) {
	path := filepath.Join(root, "web-identity.json")
	if v == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return "", nil
	}
	out := *v
	out.StateDir = IdentityStateDir
	if v.OIDC != nil {
		oidc := *v.OIDC
		oidc.ClientSecretFile = OIDCClientSecretPath
		out.OIDC = &oidc
	}
	return path, core.WriteJSON(path, out)
}
