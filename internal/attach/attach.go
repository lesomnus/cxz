// Package attach lets a gateway that nothing can dial serve a hub anyway.
//
// The gateway behind NAT opens the connection, and then the roles swap: the
// gateway serves HTTP/2 on it and the hub sends the requests. HTTP/2 has no
// such feature -- its client is whoever opened the connection -- so the swap is
// made below it, at the one interface both sides already take, net.Conn:
//
//   - the gateway serves with [http.Server.Serve] on a [net.Listener] whose
//     Accept dials out (see [Listen]);
//   - the hub reaches it with an [http.Transport] whose DialContext returns the
//     connection the gateway opened (see [Slot]).
//
// Nothing above those two interfaces knows the connection was reversed, and
// there is no tunnel protocol: what crosses is HTTP/2, multiplexing every call,
// stream, terminal and file body over the one socket.
//
// The connection is opened with an HTTP/1.1 Upgrade to the hub's own origin,
// so it passes wherever that origin is reachable -- including through a proxy
// that ends TLS in front of the hub.
package attach

import (
	"errors"
	"net/http"
	"time"
)

// Path is where a hub accepts attaching gateways, on its browser origin.
const Path = "/attach"

// protocol is the Upgrade token. After the 101, the gateway is the HTTP/2
// server and the hub is the client, with prior knowledge on both sides.
const protocol = "cxz-attach"

// tunnelAuthority marks a CONNECT stream carrying one HTTP/1.1 exchange.
// coder/websocket upgrades by hijacking an HTTP/1.1 connection, which HTTP/2
// has none of, so a request that upgrades is sent as HTTP/1.1 inside a
// CONNECT stream (RFC 9113 §8.5) and served there as HTTP/1.1.
const tunnelAuthority = "http1.attach.invalid"

// Liveness. A NAT drops an idle mapping silently, and neither side would
// notice until it next wrote; a ping on both ends keeps the mapping warm and
// turns a dead path into a closed connection, which the gateway then redials.
const (
	pingAfter   = 30 * time.Second
	pingTimeout = 15 * time.Second
)

// ErrNotAttached is a connection whose gateway is not attached right now. It
// is not "no such connection": the hub knows it, and it comes back when the
// gateway dials in again.
var ErrNotAttached = errors.New("not attached")

// UnknownCredential is what a hub answers, with 401, to a credential that it
// knows no connection for.
const UnknownCredential = "unknown attach credential"

// ErrUnknownCredential is that answer: this gateway was removed from the hub, or
// was given another credential since. A proxy's own 401 is not taken for it.
var ErrUnknownCredential = errors.New("the hub does not know this gateway")

func http2Only() *http.Protocols {
	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	return p
}

func http2Config() *http.HTTP2Config {
	return &http.HTTP2Config{SendPingTimeout: pingAfter, PingTimeout: pingTimeout}
}
