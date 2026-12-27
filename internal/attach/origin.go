package attach

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// AccessTokenPrefix begins every personal access token of a hub's users. It tells
// one from whatever else a proxy may put in an Authorization header, keeps a
// client from sending a hub some other secret, and lets a scanner find one that
// was committed somewhere.
const AccessTokenPrefix = "cxzp_"

// Loopback reports a host that is only ever this machine. A name resolving there
// is not one, so only the literals are.
func Loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ValidateOrigin reports an origin that is no hub to connect to.
func ValidateOrigin(h *url.URL) error {
	if h == nil || (h.Scheme != "https" && h.Scheme != "http") || h.Host == "" || h.User != nil || (h.Path != "" && h.Path != "/") || h.RawQuery != "" || h.Fragment != "" {
		return fmt.Errorf("hub must be https://host[:port], or http://127.0.0.1[:port], without a path")
	}
	// A credential and everything after it cross this connection; only a
	// loopback hub may carry them in plaintext.
	if h.Scheme == "http" && !Loopback(h.Hostname()) {
		return fmt.Errorf("hub %q must use https; http is accepted only for a loopback address", h)
	}
	return nil
}

// ParseOrigin reads a hub's origin, and writes it one way whichever way it was
// given, so that one hub is one login, and one that may start updates.
func ParseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("hub must be https://host[:port]")
	}
	if err = ValidateOrigin(u); err != nil {
		return "", err
	}
	host := strings.ToLower(u.Host)
	// A browser leaves these out, so the hub's own origin does as well.
	host = strings.TrimSuffix(host, map[string]string{"https": ":443", "http": ":80"}[u.Scheme])
	return u.Scheme + "://" + host, nil
}

// VerifyWith verifies a hub by the CA in a file, or, without one, by the
// system's: nil.
func VerifyWith(caFile string) (*tls.Config, error) {
	if caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("hub CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("hub CA: %s holds no PEM certificate", caFile)
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, nil
}

// Transport reaches the hub for ordinary requests to its origin, over
// connections opened as [Target.Dial] opens one: through the same proxy, and
// verified the same way. Those are HTTP/1.1, so each stream has its own.
func (t Target) Transport() *http.Transport {
	dial := func(ctx context.Context, _, address string) (net.Conn, error) {
		// What is dialed is always the hub, whatever a request says.
		if want := t.address(); address != want {
			return nil, errors.New("the request is not for " + want)
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return t.open(ctx)
	}
	return &http.Transport{
		DialContext: dial, DialTLSContext: dial,
		MaxIdleConnsPerHost: 8, IdleConnTimeout: 30 * time.Second,
	}
}

// address is the hub's host with a port.
func (t Target) address() string {
	port := t.Origin.Port()
	if port == "" {
		port = "443"
		if t.Origin.Scheme == "http" {
			port = "80"
		}
	}
	return net.JoinHostPort(t.Origin.Hostname(), port)
}
