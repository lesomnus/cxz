package webui

import (
	"context"
	"net/http"
	"strings"

	"github.com/lesomnus/cxz/internal/connectioncatalog"
)

// connectionPrefix scopes a path to one connection. Every path a gateway
// receives follows the rule -- Connect calls, `rpc-stream`, the terminal, login
// and editor sockets, attachments, `auth` -- so one connection in the UI is one
// Connection with `baseUrl = origin + "/c/" + handle`. A path without the
// prefix is the default connection's, which is what keeps a client that knows
// nothing of connections working.
const connectionPrefix = "/c/"

// scopeConnection strips the prefix naming this installation, so everything
// behind it sees the path it already understands. That is also why it runs
// outside authentication: the origin check and the catalogue reply compare
// paths, and `/c/@me/cxz.ConnectionService/List` has to reach the same answer
// as the unprefixed one -- asking through any connection gives the same list.
//
// A handle this gateway does not serve is left exactly as it arrived. The app
// shell is what tells a person their bookmark names a connection that is not
// here, and it cannot do that if the request is refused before reaching it.
//
// A handle naming a connection this gateway fronts is stripped the same way and
// marked, so what is behind decides between serving it and forwarding it. The
// mark rather than the path is what carries that, because the path behind the
// prefix is deliberately identical either way.
func scopeConnection(catalog connectioncatalog.Catalog, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handle, rest, ok := splitConnection(r.URL.Path)
		if !ok || opensBookmark(r, rest) {
			next.ServeHTTP(w, r)
			return
		}
		items, err := catalog.List(r.Context())
		if err != nil {
			http.Error(w, "invalid connection catalogue", http.StatusInternalServerError)
			return
		}
		found := connectioncatalog.Resolve(items, handle)
		if found == nil {
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		if found.GetTransport() == "gateway" {
			ctx = context.WithValue(ctx, scopedKey{}, found.GetName())
		}
		next.ServeHTTP(w, stripped(r.Clone(ctx), rest))
	})
}

// stripped is a request with the connection taken off its path. It changes r.
func stripped(r *http.Request, rest string) *http.Request {
	r.URL.Path = rest
	// RawPath only exists when it differs from Path, and the remainder of an
	// escaped path is not derivable from the decoded one. Dropping it makes
	// Path authoritative, which is what every handler behind this reads.
	r.URL.RawPath = ""
	return r
}

func opensBookmark(r *http.Request, rest string) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		strings.Contains(r.Header.Get("Accept"), "text/html") && legacyBrowserRoute(rest)
}

// Bookmarks are interpreted by this gateway's router, even if their former
// connection is offline. The connection prefix still selects the RPC target.
func legacyBrowserRoute(path string) bool {
	if path == "/" {
		return true
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch first {
	case "session", "project", "task", "account", "search", "errors", "auxiliary":
		return true
	}
	return false
}

type scopedKey struct{}

// remoteKey holds the connection itself where [browserAuth.scopeMember] found
// it. Finding it again by name could answer another one, or none: a node may be
// removed while a request to it is on its way.
type remoteKey struct{}

// scopedConnection names the connection a request was scoped to when that is
// one this gateway fronts rather than itself. Empty means this installation,
// which is also what an unprefixed path means.
func scopedConnection(r *http.Request) string {
	name, _ := r.Context().Value(scopedKey{}).(string)
	return name
}

// unscoped is the request as this gateway's own to answer.
func unscoped(r *http.Request) *http.Request {
	ctx := context.WithValue(r.Context(), scopedKey{}, "")
	return r.WithContext(context.WithValue(ctx, remoteKey{}, (*remote)(nil)))
}

// splitConnection takes the handle out of a path. The handle is one segment:
// `@alias` as a name, or an id. net/http has already decoded the path, so a
// `%40` written by a client arrives as `@` and needs no second decoding.
func splitConnection(path string) (handle, rest string, ok bool) {
	after, found := strings.CutPrefix(path, connectionPrefix)
	if !found || after == "" {
		return "", "", false
	}
	handle, rest, found = strings.Cut(after, "/")
	if handle == "" {
		return "", "", false
	}
	if !found {
		// `/c/@me` alone is that connection's root.
		return handle, "/", true
	}
	return handle, "/" + rest, true
}
