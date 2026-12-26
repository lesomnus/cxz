//go:build !windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/webconfig"
)

// hostGateway is the web gateway's own configuration. A browser changes the
// addresses in web.json and nothing else of it, and `cxz web up` on the host
// applies them: that replaces the server that would be answering, and may move
// it to where the browser cannot follow.
type hostGateway struct {
	root   string
	status func(context.Context, string, webconfig.Config, string) (installer.WebState, error)
}

// errGateway leaves out why, which quotes the file.
var errGateway = hostadmin.Refuse(http.StatusConflict, "web.json cannot be read; run cxz web status on the host to see why and correct it")

type gatewayDocument struct {
	installer.WebState
	// Editable is whether there is a web.json to edit.
	Editable bool   `json:"editable"`
	Revision string `json:"revision,omitempty"`
	TLSProxy bool   `json:"tls_proxy,omitempty"`
	// Error is why the container's state is not known.
	Error string `json:"error,omitempty"`
}

type gatewayInput struct {
	installer.WebAddress
	Revision string `json:"revision"`
}

func (g hostGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path != hostadmin.Prefix+"gateway":
		http.NotFound(w, r)
	case !hostadmin.Changes(r):
		hostadmin.Read(func(r *http.Request) (gatewayDocument, error) { return g.read(r.Context()) })(w, r)
	case r.Method == http.MethodPut:
		hostadmin.Change(4<<10, g.save)(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (g hostGateway) read(ctx context.Context) (gatewayDocument, error) {
	var out gatewayDocument
	var cfg webconfig.Config
	path, applied := webconfig.DefaultPath(g.root), filepath.Join(g.root, "web-installation.json")
	saved, savedErr := webconfig.Load(applied, false)
	if savedErr == nil {
		cfg = saved
	}
	switch data, err := os.ReadFile(path); {
	case err == nil:
		out.Editable, out.Revision = true, gatewayRevision(data)
		if cfg, err = webconfig.Load(path, false); err != nil {
			return out, errGateway
		}
	case !os.IsNotExist(err):
		return out, err
	case savedErr == nil:
		path = applied
	default:
		path = ""
	}
	state, err := g.status(ctx, g.root, cfg, path)
	out.WebState, out.TLSProxy = state, cfg.TLSProxy
	if err != nil {
		out.Error = hostadmin.Plain(err)
	}
	return out, nil
}

func (g hostGateway) save(ctx context.Context, v gatewayInput) (gatewayDocument, string, error) {
	var none gatewayDocument
	lock, err := core.Lock(filepath.Join(g.root, "install.lock"))
	if err != nil {
		return none, "", hostadmin.Refuse(http.StatusConflict, "the installation is being changed on the host; try again")
	}
	defer lock.Close()
	path := webconfig.DefaultPath(g.root)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return none, "", hostadmin.Refuse(http.StatusConflict, "this gateway has no web.json; it is configured on the host")
	}
	if err != nil {
		return none, "", err
	}
	if v.Revision != gatewayRevision(data) {
		return none, "", hostadmin.Refuse(http.StatusConflict, "web.json has changed on the host; look at it again")
	}
	cfg, err := webconfig.Load(path, false)
	if err != nil {
		return none, "", errGateway
	}
	before := installer.WebAddress{Listen: cfg.Listen, Origin: cfg.Origin}
	cfg.Listen, cfg.Origin = v.Listen, v.Origin
	if err = installer.CheckWeb(cfg); err != nil {
		return none, "", hostadmin.Refuse(http.StatusUnprocessableEntity, hostadmin.Plain(err))
	}
	if err = webconfig.Set(path, map[string]any{"listen": v.Listen, "origin": v.Origin}); err != nil {
		return none, "", err
	}
	said := fmt.Sprintf("web.json listen %q to %q, origin %q to %q", before.Listen, v.Listen, before.Origin, v.Origin)
	out, err := g.read(ctx)
	return out, said, err
}

func gatewayRevision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}
