package attach

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// environmentProxy resolves a proxy from HTTPS_PROXY, HTTP_PROXY and NO_PROXY
// exactly as net/http does for its own requests.
func environmentProxy(u *url.URL) (*url.URL, error) {
	return http.ProxyFromEnvironment(&http.Request{URL: u})
}

// reach opens a byte stream to host, the hub's address: directly, or through
// the proxy that applies to the hub's origin.
func (t Target) reach(ctx context.Context, host string) (net.Conn, error) {
	lookup := t.Proxy
	if lookup == nil {
		lookup = environmentProxy
	}
	proxy, err := lookup(t.Origin)
	if err != nil {
		// The error is not repeated: it quotes the setting, credentials and all.
		return nil, errors.New("the proxy configured for the hub is not a valid URL; check HTTPS_PROXY and HTTP_PROXY")
	}
	d := net.Dialer{KeepAlive: pingAfter}
	if proxy == nil {
		return d.DialContext(ctx, "tcp", host)
	}

	// Named without its userinfo altogether. URL.Redacted keeps the user name,
	// and some proxies take a token there.
	name := (&url.URL{Scheme: proxy.Scheme, Host: proxy.Host}).String()
	port := proxy.Port()
	switch proxy.Scheme {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
	default:
		return nil, fmt.Errorf("proxy %s: unsupported scheme %q, want http or https", name, proxy.Scheme)
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(proxy.Hostname(), port))
	if err != nil {
		return nil, fmt.Errorf("proxy %s: %w", name, err)
	}
	if proxy.Scheme == "https" {
		cfg := &tls.Config{}
		if t.ProxyTLS != nil {
			cfg = t.ProxyTLS.Clone()
		}
		cfg.ServerName = proxy.Hostname()
		cfg.NextProtos = []string{"http/1.1"}
		tc := tls.Client(conn, cfg)
		if err = tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, fmt.Errorf("proxy %s: %w", name, err)
		}
		conn = tc
	}
	tunnel, err := connect(ctx, conn, proxy.User, host)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("proxy %s: %w", name, err)
	}
	return tunnel, nil
}

// connect asks the proxy on conn for a tunnel to host. A plaintext hub is
// tunnelled too: the connection is taken over after the Upgrade, which a proxy
// forwarding individual requests would not allow.
func connect(ctx context.Context, conn net.Conn, user *url.Userinfo, host string) (net.Conn, error) {
	// A proxy can take the connection and then say nothing.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })

	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: host},
		Host:   host,
		Header: http.Header{},
	}
	if user != nil {
		password, _ := user.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user.Username()+":"+password)))
	}
	br := bufio.NewReader(conn)
	err := req.Write(conn)
	var res *http.Response
	if err == nil {
		res, err = http.ReadResponse(br, req)
	}
	if !stop() {
		// The deadline above is set, or about to be: conn is of no more use.
		return nil, fmt.Errorf("CONNECT %s: %w", host, ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("CONNECT %s: %w", host, err)
	}
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("refused CONNECT %s: %s", host, res.Status)
	}
	return hidden(conn, br), nil
}
