// Package publicfetch gets a file from a URL that somebody else chose.
//
// The Manager is where services answer that nobody outside should reach: on
// its own host, in the cluster, at a cloud's metadata address. So a URL is
// followed only to addresses of the public internet, by https, and with nothing
// that says who asks.
package publicfetch

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	maxURL       = 2048
	maxRedirects = 5
	timeout      = 90 * time.Second
	// atOnce is how many files are fetched at a time.
	atOnce = 2
)

var (
	errNotPublic = errors.New("not a public address")
	errRedirect  = errors.New("redirect refused")
)

// Fetcher gets files. The zero value is the one to use.
type Fetcher struct {
	// Resolve and Dial take the place of the system's, for tests. What is
	// dialed is an address that was found to be public, so neither gets
	// around that.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial    func(ctx context.Context, network, address string) (net.Conn, error)
	TLS     *tls.Config
	// Timeout is for all of it, redirects included.
	Timeout time.Duration
}

var turns = make(chan struct{}, atOnce)

// Check reads a URL, and refuses one that is not to be fetched.
func Check(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case len(raw) > maxURL:
		return nil, invalid("the URL is longer than %d characters", maxURL)
	case err != nil || u.Host == "" || u.Hostname() == "" || u.Opaque != "":
		return nil, invalid("not a URL to fetch")
	case u.Scheme != "https":
		return nil, invalid("only an https URL is fetched")
	case u.User != nil:
		return nil, invalid("the URL has a user name or a password in it, and none is sent")
	}
	return u, nil
}

func invalid(format string, args ...any) error {
	return status.Errorf(codes.InvalidArgument, format, args...)
}

// Shown is a URL as it may be kept and shown: a query can hold a secret.
func Shown(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

// Get is [Fetcher.Fetch] into memory.
func (f Fetcher) Get(ctx context.Context, raw string, limit int64) ([]byte, error) {
	var b bytes.Buffer
	if _, err := f.Fetch(ctx, raw, &b, limit); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Fetch writes what a URL has, at most limit bytes, and answers how many those
// are. Errors are gRPC statuses, and do not say what address a name has. After
// one, a part may have been written.
func (f Fetcher) Fetch(ctx context.Context, raw string, w io.Writer, limit int64) (int64, error) {
	u, err := Check(raw)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, cmpOr(f.Timeout, timeout))
	defer cancel()
	select {
	case turns <- struct{}{}:
		defer func() { <-turns }()
	case <-ctx.Done():
		return 0, status.Error(codes.ResourceExhausted, "too many files are being fetched; try again")
	}
	transport := &http.Transport{
		// A proxy would be what is connected to, and not the address.
		Proxy:                  nil,
		DialContext:            f.dial,
		TLSClientConfig:        f.TLS.Clone(),
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  20 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		ForceAttemptHTTP2:      true,
		// The digest is of what is served, not of what that unpacks to.
		DisableCompression: true,
		DisableKeepAlives:  true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("%w: more than %d", errRedirect, maxRedirects)
		}
		if _, err := Check(r.URL.String()); err != nil {
			return fmt.Errorf("%w: %s", errRedirect, status.Convert(err).Message())
		}
		// It would tell the next host of the query of this one.
		r.Header.Del("Referer")
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, invalid("not a URL to fetch")
	}
	req.Header.Set("User-Agent", "cxz")
	res, err := client.Do(req)
	if err != nil {
		return 0, refusal(ctx, u.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, status.Errorf(codes.FailedPrecondition, "%s answered %s", u.Host, res.Status)
	}
	if res.ContentLength > limit {
		return 0, tooLarge(fmt.Sprintf("%.1f MiB", float64(res.ContentLength)/(1<<20)), limit)
	}
	n, err := io.Copy(w, io.LimitReader(res.Body, limit))
	if err != nil {
		return 0, refusal(ctx, u.Host, err)
	}
	// At the limit, the EOF from LimitReader says nothing about whether
	// the response itself ended cleanly. Check its final chunk as well.
	if n == limit {
		if more, err := io.ReadFull(res.Body, make([]byte, 1)); more > 0 {
			return 0, tooLarge("more", limit)
		} else if err != io.EOF {
			return 0, refusal(ctx, u.Host, err)
		}
	}
	// A cancelled request can race the end of the response. Even a clean
	// EOF must not commit a download whose deadline has already passed.
	if err := ctx.Err(); err != nil {
		return 0, refusal(ctx, u.Host, err)
	}
	return n, nil
}

func cmpOr(d, other time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return other
}

func tooLarge(has string, limit int64) error {
	return status.Errorf(codes.FailedPrecondition, "the file at the URL is larger than %d MiB, the most that is fetched: it has %s; make several of it", limit>>20, has)
}

func refusal(ctx context.Context, host string, err error) error {
	switch {
	case errors.Is(err, errNotPublic):
		return invalid("%s, or where it redirects to, is not at a public address", host)
	case errors.Is(err, errRedirect):
		_, why, _ := strings.Cut(err.Error(), errRedirect.Error()+": ")
		return status.Errorf(codes.FailedPrecondition, "%s redirects to where nothing is fetched: %s", host, why)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return status.Errorf(codes.DeadlineExceeded, "%s took too long", host)
	case ctx.Err() != nil:
		return status.FromContextError(ctx.Err()).Err()
	}
	var name *net.DNSError
	if errors.As(err, &name) {
		return status.Errorf(codes.Unavailable, "%s has no address", host)
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return status.Errorf(codes.Unavailable, "the certificate of %s is not trusted", host)
	}
	return status.Errorf(codes.Unavailable, "%s could not be reached", host)
}

// dial connects to the address it looked at. A name that is looked up twice
// can have a public address the first time only.
func (f Fetcher) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	resolve := f.Resolve
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs := []netip.Addr{}
	if literal, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, literal)
	} else if addrs, err = resolve(ctx, host); err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, &net.DNSError{Err: "no address", Name: host, IsNotFound: true}
	}
	// One that is not public beside others that are is somebody trying.
	if slices.ContainsFunc(addrs, func(a netip.Addr) bool { return !Public(a) }) {
		return nil, errNotPublic
	}
	dial := f.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second, Control: control}).DialContext
	}
	for _, a := range addrs {
		var conn net.Conn
		if conn, err = dial(ctx, network, net.JoinHostPort(a.Unmap().String(), port)); err == nil {
			return conn, nil
		}
	}
	return nil, err
}

// control looks once more at what a socket is about to connect to.
func control(_, address string, _ syscall.RawConn) error {
	if at, err := netip.ParseAddrPort(address); err != nil || !Public(at.Addr()) {
		return errNotPublic
	}
	return nil
}

func prefixes(all ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range all {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

var (
	// The IPv4 blocks that are not of the public internet (RFC 6890).
	special4 = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3")
	global6 = netip.MustParsePrefix("2000::/3")
	// The parts of it that lead into IPv4 or are set aside: Teredo, benchmarks
	// and others of the IETF's, examples, and 6to4.
	special6 = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
	// An IPv4 address behind a translator is in the last four bytes.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
)

// Public reports an address on the public internet.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if a.Zone() != "" || !a.IsValid() {
		return false
	}
	within := func(p netip.Prefix) bool { return p.Contains(a) }
	if a.Is4() {
		return !slices.ContainsFunc(special4, within)
	}
	if nat64.Contains(a) {
		b := a.As16()
		return Public(netip.AddrFrom4([4]byte(b[12:])))
	}
	return global6.Contains(a) && !slices.ContainsFunc(special6, within)
}
