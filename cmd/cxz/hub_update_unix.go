//go:build !windows

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webconfig"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

// hubSession is signed in to a hub with the web access token that its host has,
// as a browser would be. That token is the hub's administrator.
type hubSession struct {
	client *http.Client
	origin string
	cookie string
}

func administerHub(ctx context.Context, c *xli.Command) (hubAdmin, error) {
	state, err := hubState(c)
	if err != nil {
		return nil, err
	}
	path := flg.MustGet[string](c, "config")
	if path == "" {
		path = webconfig.DefaultPath(state)
	} else if path, err = filepath.Abs(path); err != nil {
		return nil, err
	}
	return signInToHub(ctx, state, path)
}

// administeredHere is the hub this host has, if it has one that can be signed in
// to.
func administeredHere(ctx context.Context, state string) (hubAdmin, string, bool) {
	hub, err := signInToHub(ctx, state, webconfig.DefaultPath(state))
	if err != nil {
		return nil, "", false
	}
	return hub, hub.origin, true
}

func signInToHub(ctx context.Context, state, path string) (*hubSession, error) {
	cfg, err := webconfig.Load(path, false)
	if errors.Is(err, os.ErrNotExist) || err == nil && cfg.Identity == nil {
		return nil, fmt.Errorf("no hub runs on this host; run this on the hub's, or start updates of your own nodes in the hub's settings. An access token does not start them")
	}
	if err != nil {
		return nil, err
	}
	if v := cfg.Identity.TokenLogin; v != nil && !*v {
		return nil, fmt.Errorf("this hub's token_login is off, so its host cannot sign in; start updates in the hub's settings")
	}
	if cfg.TokenFile == "" {
		cfg.TokenFile = webconfig.TokenPath(state)
	}
	token, err := transport.ReadToken(cfg.TokenFile)
	if err != nil {
		return nil, err
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil {
		return nil, err
	}
	if err = attach.ValidateOrigin(origin); err != nil {
		return nil, err
	}
	target := attach.Target{Origin: origin}
	if cfg.Certificate != "" {
		// Its own may be signed by nobody the system knows.
		pem, err := os.ReadFile(cfg.Certificate)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		pool.AppendCertsFromPEM(pem)
		target.TLS = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	s := &hubSession{origin: strings.TrimSuffix(origin.String(), "/"), client: &http.Client{
		Transport: target.Transport(), Timeout: time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	res, _, err := s.do(ctx, http.MethodPost, "/auth/login", map[string]string{"token": token})
	if err != nil {
		return nil, err
	}
	for _, c := range res.Cookies() {
		s.cookie = c.Name + "=" + c.Value
	}
	if s.cookie == "" {
		return nil, fmt.Errorf("%s gave no session; is it the hub of this host?", s.origin)
	}
	return s, nil
}

func (s *hubSession) do(ctx context.Context, method, path string, in any) (*http.Response, []byte, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.origin+path, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Origin", s.origin)
	req.Header.Set("Content-Type", "application/json")
	if s.cookie != "" {
		req.Header.Set("Cookie", s.cookie)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("reach hub %s: %w", s.origin, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return res, nil, err
	}
	if res.StatusCode >= 300 {
		var v struct {
			Reason string `json:"reason"`
		}
		said := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &v) == nil && v.Reason != "" {
			said = v.Reason
		} else if len(said) > 300 || said == "" {
			said = res.Status
		}
		return res, data, fmt.Errorf("hub %s: %s", s.origin, tsvCell(said))
	}
	return res, data, nil
}

func (s *hubSession) Updates(ctx context.Context) ([]hubclient.NodeUpdate, error) {
	_, data, err := s.do(ctx, http.MethodGet, "/hub/updates?all=true", nil)
	if err != nil {
		return nil, err
	}
	var v struct {
		Nodes []hubclient.NodeUpdate `json:"nodes"`
	}
	if json.Unmarshal(data, &v) != nil || v.Nodes == nil {
		return nil, fmt.Errorf("the hub that runs is older than this; run cxz web up")
	}
	return v.Nodes, nil
}

func (s *hubSession) Start(ctx context.Context, node, to string) (startedUpdates, error) {
	in := map[string]any{"to": to}
	if node != "" {
		in["node"] = node
	} else {
		in["all"], in["everybody"] = true, true
	}
	var v startedUpdates
	_, data, err := s.do(ctx, http.MethodPost, "/hub/updates", in)
	if e := json.Unmarshal(data, &v); err == nil {
		err = e
	}
	return v, err
}

func (s *hubSession) Cancel(ctx context.Context, id string) error {
	_, _, err := s.do(ctx, http.MethodDelete, "/hub/updates/"+url.PathEscape(id), nil)
	return err
}

// Close ends the session, so that none is left behind for each command.
func (s *hubSession) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, _ = s.do(ctx, http.MethodPost, "/auth/logout", nil)
	s.client.CloseIdleConnections()
}
