// Package webconfig holds the shared foreground and installed web configuration.
package webconfig

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webui"
	"github.com/tailscale/hujson"
)

type Config struct {
	Listen          string `json:"listen"`
	Origin          string `json:"origin"`
	Certificate     string `json:"tls_cert,omitempty"`
	Key             string `json:"tls_key,omitempty"`
	TokenFile       string `json:"access_token_file,omitempty"`
	ConnectionAlias string `json:"connection_alias,omitempty"`
	ConnectionID    string `json:"connection_id,omitempty"`
	// TLSProxy serves an https origin whose TLS a proxy in front ends.
	TLSProxy bool `json:"tls_proxy,omitempty"`
	// Connections are other gateways this one fronts, reached by the browser at
	// this origin under /c/. Their sessions are held by this gateway, so the
	// access token of each stays on this side and never enters a browser.
	Connections []Connection `json:"connections,omitempty"`
	// Hub is a gateway this one attaches to by dialing out, for when nothing
	// can dial this one: it then appears there as a connection.
	Hub *Hub `json:"hub,omitempty"`
	// Identity is who may sign in to this gateway and what they reach, when
	// that is more than its one owner.
	Identity *Identity `json:"identity,omitempty"`
	// HostChanges lets whoever owns this installation change its host's settings
	// from a browser.
	HostChanges bool `json:"host_changes,omitempty"`
}

// Connection is another installation's gateway. The id is that installation's
// own where it is known, so one installation keeps one id wherever it appears.
type Connection struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Origin string `json:"origin,omitempty"`
	// TokenFile signs in to the gateway at Origin, or, for an attached
	// connection, is the credential that gateway presents when it dials in.
	TokenFile string `json:"access_token_file"`
	// Attach is a gateway this one cannot dial; it dials in. It has no origin.
	Attach bool `json:"attach,omitempty"`
}

// Hub is where an attaching gateway dials.
type Hub struct {
	// Origin is the hub's browser origin.
	Origin string `json:"origin"`
	// TokenFile is the attach credential the hub issued for this gateway.
	TokenFile string `json:"token_file"`
	// CAFile verifies the hub instead of the system roots, for a hub with a
	// private certificate.
	CAFile string `json:"ca_file,omitempty"`
}

// HubTokenPath and HubCAPath are where an installed gateway reads its hub's
// files, mounted the way its own token is.
const (
	HubTokenPath = "/web/hub-token"
	HubCAPath    = "/web/hub-ca.pem"
)

func Load(path string, optional bool) (Config, error) {
	c := Config{Listen: "127.0.0.1:7350"}
	f, err := os.Open(path)
	if optional && os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 65536))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, fmt.Errorf("web config: %w", err)
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("web config: expected one JSON object")
	}
	c.Resolve(filepath.Dir(path))
	return c, nil
}

func (c *Config) Resolve(base string) {
	paths := []*string{&c.Certificate, &c.Key, &c.TokenFile}
	if c.Hub != nil {
		paths = append(paths, &c.Hub.TokenFile, &c.Hub.CAFile)
	}
	paths = append(paths, c.Identity.paths()...)
	for _, p := range paths {
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(base, *p)
		}
	}
}

func (c Config) Runtime() (webui.Config, error) {
	token, err := transport.ReadToken(c.TokenFile)
	if err != nil {
		return webui.Config{}, err
	}
	v := webui.Config{Listen: c.Listen, Origin: c.Origin, Certificate: c.Certificate, Key: c.Key, Token: token, TLSProxy: c.TLSProxy, ConnectionAlias: c.ConnectionAlias, HostChanges: c.HostChanges}
	if c.ConnectionID != "" {
		v.ConnectionID, err = uuid.Parse(c.ConnectionID)
		if err != nil || v.ConnectionID == uuid.Nil {
			return v, fmt.Errorf("connection_id must be a UUID")
		}
	}
	for _, r := range c.Connections {
		entry := connectioncatalog.Remote{Name: r.Name, Origin: r.Origin, TokenFile: r.TokenFile, Attach: r.Attach}
		if r.ID != "" {
			id, err := uuid.Parse(r.ID)
			if err != nil || id == uuid.Nil {
				return v, fmt.Errorf("connection %s: id must be a UUID", r.Name)
			}
			entry.ID = id
		}
		// A connection the browser cannot put in a path is not reachable, so it
		// is refused here rather than silently dropped from the catalogue.
		if !connectioncatalog.Addressable(r.Name) {
			return v, fmt.Errorf("connection name must be 1-40 lowercase letters, digits or hyphens and start with a letter or digit: %q", r.Name)
		}
		if r.TokenFile == "" {
			return v, fmt.Errorf("connection %s: access_token_file is required", r.Name)
		}
		if r.Attach && r.Origin != "" {
			return v, fmt.Errorf("connection %s: an attached connection dials in and has no origin", r.Name)
		}
		v.Connections = append(v.Connections, entry)
	}
	if v.Attach, err = c.Hub.target(); err != nil {
		return v, err
	}
	if v.Identity, err = c.identity(); err != nil {
		return v, err
	}
	if err = v.Validate(); err != nil {
		return v, err
	}
	// Validate has already refused a certificate paired with an http origin, and
	// a missing one paired with https, so an empty pair here means plaintext.
	if c.Certificate != "" {
		if _, err = tls.LoadX509KeyPair(c.Certificate, c.Key); err != nil {
			return v, fmt.Errorf("web TLS: %w", err)
		}
	}
	paths := []string{c.Certificate, c.Key, c.TokenFile}
	for _, r := range c.Connections {
		paths = append(paths, r.TokenFile)
	}
	if c.Hub != nil {
		paths = append(paths, c.Hub.TokenFile, c.Hub.CAFile)
	}
	if c.Identity != nil {
		if c.Identity.OIDC != nil {
			paths = append(paths, c.Identity.OIDC.ClientSecretFile, c.Identity.OIDC.CAFile)
		}
		if r := c.Identity.Roster; r != nil {
			paths = append(paths, r.KeyFile, r.CAFile)
		}
		// An installed gateway is given this directory whole and writable, so
		// it must not be one that keeps anything else, such as this
		// configuration's own.
		for _, p := range paths {
			if p != "" && Contains(c.Identity.StateDir, p) {
				return v, fmt.Errorf("identity state_dir %s also holds %s; give the hub a directory of its own", c.Identity.StateDir, p)
			}
		}
		paths = append(paths, c.Identity.StateDir)
	}
	for _, p := range paths {
		if strings.ContainsAny(p, ",\n\r") {
			return v, fmt.Errorf("unsupported web file path")
		}
	}
	return v, nil
}

func (h *Hub) target() (*attach.Target, error) {
	if h == nil {
		return nil, nil
	}
	origin, err := url.Parse(h.Origin)
	if err != nil || h.Origin == "" {
		return nil, fmt.Errorf("hub origin must be https://host[:port]")
	}
	token, err := transport.ReadToken(h.TokenFile)
	if err != nil {
		return nil, fmt.Errorf("hub token: %w", err)
	}
	t := &attach.Target{Origin: origin, Token: token}
	if t.TLS, err = attach.VerifyWith(h.CAFile); err != nil {
		return nil, err
	}
	return t, nil
}

// SetHub replaces the hub in a configuration file; see [Set].
func SetHub(path string, h Hub) error { return Set(path, map[string]any{"hub": h}) }

// Set replaces top-level settings in a configuration file and leaves the rest of
// the file as it was written. The file has to be one [Load] takes.
func Set(path string, values map[string]any) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc, err := hujson.Parse(body)
	if err != nil {
		return fmt.Errorf("web config: %w", err)
	}
	type operation struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	var patch []operation
	for _, name := range slices.Sorted(maps.Keys(values)) {
		patch = append(patch, operation{"add", "/" + name, values[name]})
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	if err = doc.Patch(data); err != nil {
		return fmt.Errorf("web config: %w", err)
	}
	doc.Format()
	return core.WriteFile(path, doc.Pack())
}

// ConnectionsPath is where the gateway container reads the connections it
// fronts. The file is generated rather than the host's own settings: a token
// path that means something on the host means nothing inside the container, so
// the paths are rewritten to where they are mounted, the way the gateway's own
// token already is.
const ConnectionsPath = "/web/connections.json"

// ConnectionTokenDir is where each fronted connection's token is mounted.
const ConnectionTokenDir = "/web/connections"

type connectionsFile struct {
	Connections []Connection `json:"connections"`
}

// LoadConnections reads a generated connections file. It is not a whole
// configuration and is not validated as one: the gateway's own origin, token
// and TLS arrive as flags, and this says only which other gateways it fronts.
func LoadConnections(path string) ([]Connection, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var v connectionsFile
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err = d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return v.Connections, nil
}

// WriteConnections writes what the container will read, with each token path
// replaced by where that token is mounted. It returns the host path to mount at
// ConnectionsPath, or "" when there is nothing to front.
func WriteConnections(root string, connections []Connection) (string, error) {
	path := filepath.Join(root, "web-connections.json")
	if len(connections) == 0 {
		// Nothing to front. Removing it keeps a gateway from reading what a
		// previous configuration left behind.
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return "", nil
	}
	out := connectionsFile{Connections: make([]Connection, 0, len(connections))}
	for _, c := range connections {
		c.TokenFile = ConnectionTokenDir + "/" + c.Name
		out.Connections = append(out.Connections, c)
	}
	body, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(path, append(body, '\n'), 0600); err != nil {
		return "", err
	}
	return path, nil
}
