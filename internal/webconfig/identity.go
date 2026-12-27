package webconfig

import (
	"crypto/x509"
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
	// TokenLogin is the local installation owner's sign-in. It defaults off
	// whenever a directory is configured.
	TokenLogin *bool   `json:"token_login,omitempty"`
	OIDC       *OIDC   `json:"oidc,omitempty"`
	Roster     *Roster `json:"roster,omitempty"`
}

type Roster struct {
	Address     string `json:"address"`
	KeyFile     string `json:"key_file"`
	Tenant      string `json:"tenant,omitempty"`
	App         string `json:"app,omitempty"`
	Account     string `json:"account,omitempty"`
	CAFile      string `json:"ca_file,omitempty"`
	Insecure    bool   `json:"insecure,omitempty"`
	CLIClientID string `json:"cli_client_id,omitempty"`
	Audience    string `json:"audience,omitempty"`
}

type OIDC struct {
	Issuer           string `json:"issuer"`
	ClientID         string `json:"client_id"`
	ClientSecretFile string `json:"client_secret_file"`
	// CAFile holds the PEM certificates of authorities the provider is trusted
	// by, besides the system's.
	CAFile string   `json:"ca_file,omitempty"`
	Scopes []string `json:"scopes,omitempty"`
}

// Where an installed gateway finds its identity settings, the directory it may
// write to, and the provider's client secret and CA.
const (
	RosterKeyPath        = "/web/roster-key"
	RosterCAPath         = "/web/roster-ca.pem"
	IdentityPath         = "/web/identity.json"
	IdentityStateDir     = "/web/hub"
	OIDCClientSecretPath = "/web/oidc-client-secret"
	OIDCCAPath           = "/web/oidc-ca.pem"
)

// TokenLoginEnabled reports whether the access token signs anybody in.
func (c Config) TokenLoginEnabled() bool {
	if i := c.Identity; i != nil {
		if i.TokenLogin != nil {
			return *i.TokenLogin
		}
		return i.Roster == nil
	}
	return true
}

func (v *Identity) paths() []*string {
	if v == nil {
		return nil
	}
	out := []*string{&v.StateDir}
	if v.OIDC != nil {
		out = append(out, &v.OIDC.ClientSecretFile, &v.OIDC.CAFile)
	}
	if v.Roster != nil {
		out = append(out, &v.Roster.KeyFile, &v.Roster.CAFile)
	}
	return out
}

func (c Config) identity() (*webui.Identity, error) {
	v := c.Identity
	if v == nil {
		return nil, nil
	}
	out := &webui.Identity{StateDir: v.StateDir, TokenLogin: c.TokenLoginEnabled()}
	if o := v.OIDC; o != nil {
		secret, err := readSecret(o.ClientSecretFile)
		if err != nil {
			return nil, fmt.Errorf("identity oidc client_secret_file: %w", err)
		}
		roots, err := providerRoots(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("identity oidc ca_file: %w", err)
		}
		out.OIDC = &webui.OIDC{Issuer: o.Issuer, ClientID: o.ClientID, ClientSecret: secret, RootCAs: roots, Scopes: o.Scopes}
	}
	if r := v.Roster; r != nil {
		key, err := readSecret(r.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("identity roster key_file: %w", err)
		}
		d := &webui.Roster{Address: r.Address, Key: key, Tenant: r.Tenant, App: r.App, Account: r.Account, Insecure: r.Insecure, CLIClientID: r.CLIClientID, Audience: r.Audience}
		if r.CAFile != "" {
			d.CA, err = os.ReadFile(r.CAFile)
			if err != nil {
				return nil, fmt.Errorf("identity roster ca_file: %w", err)
			}
		}
		out.Roster = d
	}
	return out, nil
}

// providerRoots is the system's authorities and those in a file, or, without
// one, nil: the system's alone. They are added and not replaced, unlike a hub's
// ca_file, because discovery may name endpoints of the provider elsewhere.
func providerRoots(caFile string) (*x509.CertPool, error) {
	if caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("system roots: %w", err)
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no PEM certificate", caFile)
	}
	return pool, nil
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
		if oidc.CAFile != "" {
			oidc.CAFile = OIDCCAPath
		}
		out.OIDC = &oidc
	}
	if v.Roster != nil {
		r := *v.Roster
		r.KeyFile = RosterKeyPath
		if r.CAFile != "" {
			r.CAFile = RosterCAPath
		}
		out.Roster = &r
	}
	return path, core.WriteJSON(path, out)
}
