// Package fetchtest gives tests a public host, https://example.com, that is a
// server of their own. Every rule of [publicfetch] is in force; only the last
// step, to a socket, leads elsewhere.
package fetchtest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/lesomnus/cxz/internal/publicfetch"
)

func Serve(t testing.TB, h http.HandlerFunc) publicfetch.Fetcher {
	t.Helper()
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	return publicfetch.Fetcher{
		TLS: &tls.Config{RootCAs: pool},
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host != "example.com" {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
		},
	}
}
