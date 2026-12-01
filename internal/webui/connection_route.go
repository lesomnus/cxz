package webui

import (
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
// Routing such a handle to another installation is what an attached gateway
// will add; one connection is all this one has.
func scopeConnection(catalog connectioncatalog.Catalog, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handle, rest, ok := splitConnection(r.URL.Path)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		items, err := catalog.List(r.Context())
		if err != nil {
			http.Error(w, "invalid connection catalogue", http.StatusInternalServerError)
			return
		}
		if connectioncatalog.Resolve(items, handle) == nil {
			next.ServeHTTP(w, r)
			return
		}
		scoped := r.Clone(r.Context())
		scoped.URL.Path = rest
		// RawPath only exists when it differs from Path, and the remainder of an
		// escaped path is not derivable from the decoded one. Dropping it makes
		// Path authoritative, which is what every handler behind this reads.
		scoped.URL.RawPath = ""
		next.ServeHTTP(w, scoped)
	})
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
