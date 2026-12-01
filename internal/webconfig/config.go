// Package webconfig holds the shared foreground and installed web configuration.
package webconfig

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webui"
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
}

// Connection is another installation's gateway. The id is that installation's
// own where it is known, so one installation keeps one id wherever it appears.
type Connection struct {
	Name      string `json:"name"`
	ID        string `json:"id,omitempty"`
	Origin    string `json:"origin"`
	TokenFile string `json:"access_token_file"`
}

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
	for _, p := range []*string{&c.Certificate, &c.Key, &c.TokenFile} {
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
	v := webui.Config{Listen: c.Listen, Origin: c.Origin, Certificate: c.Certificate, Key: c.Key, Token: token, TLSProxy: c.TLSProxy, ConnectionAlias: c.ConnectionAlias}
	if c.ConnectionID != "" {
		v.ConnectionID, err = uuid.Parse(c.ConnectionID)
		if err != nil || v.ConnectionID == uuid.Nil {
			return v, fmt.Errorf("connection_id must be a UUID")
		}
	}
	for _, r := range c.Connections {
		entry := connectioncatalog.Remote{Name: r.Name, Origin: r.Origin, TokenFile: r.TokenFile}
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
		v.Connections = append(v.Connections, entry)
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
	for _, p := range paths {
		if strings.ContainsAny(p, ",\n\r") {
			return v, fmt.Errorf("unsupported web file path")
		}
	}
	return v, nil
}
