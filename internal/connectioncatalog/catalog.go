// Package connectioncatalog answers which connections a client may attach to.
//
// A connection is a fact about the client rather than about a Manager -- a
// Manager does not know what name it was dialled by -- so the authority is
// whatever the client talked to first: the settings file a CLI read, or the
// gateway a browser signed in to. That is why an installed Manager keeps
// answering Unimplemented for this one resource (see the comment on
// cxz.Connection and server/lifecycle/stack.go), and why the catalog lives
// beside the clients instead of behind them.
//
// Each answer is a list of cxz.Connection rows and nothing else. How to reach
// one is a separate question with a separate answer, because the two vary
// independently: a settings file and an attached manager can both say "this
// connection exists" while being reached in completely different ways.
package connectioncatalog

import (
	"context"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/resourceid"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/resource"
)

// connectionDomain is cxz.Connection's own, declared beside the entity.
const connectionDomain = 12

// Catalog is the list, and only the list. No credential appears in a row --
// not a token, not a token path, not a certificate path -- so a catalog can be
// published to a browser without redacting anything first.
type Catalog interface {
	List(ctx context.Context) ([]*resource.Connection, error)
}

// DefaultAlias is what an installation that was never given a name is called.
const DefaultAlias = "local"

// Origin is the catalog of a gateway that serves exactly itself: the browser
// got here somehow, and that is the one connection it has. Read-only, because
// the origin a page was served from is not something the page may forget.
type Origin struct {
	// Alias names it. Empty is "local", which is what an installation that was
	// never given a name is called.
	Alias string
	// ID is the connection's identity when the installation has one. Zero
	// derives a stable one from the origin, so a browser bookmark keeps
	// resolving across restarts.
	ID uuid.UUID
	// Target is the origin the gateway serves, which is also how it is reached.
	Target string
}

func (o Origin) List(context.Context) ([]*resource.Connection, error) {
	name := o.Alias
	if name == "" {
		name = DefaultAlias
	}
	id := o.ID
	if id == uuid.Nil {
		id = uuid.NewSHA1(uuid.NameSpaceURL, []byte(o.Target))
	}
	return []*resource.Connection{resource.Connection_builder{
		Id: id[:], Name: name, Target: o.Target, Transport: "origin",
		IsDefault: true, ReadOnly: true,
	}.Build()}, nil
}

// Settings is the catalog of a client that reads connections from
// settings.jsonc. It contacts nothing: that is the property `cxz connection ls`
// has and must keep, because a list of where things are is most wanted when
// none of them answers.
type Settings struct {
	Config settings.Config
	// State resolves ${STATE} in a target or token path.
	State string
	// Transport reports what the client will actually attach by, which is not
	// always the target's scheme: an enrolled ssh entry reaches a relay over
	// mutual TLS, and reporting ssh would describe a channel that carries
	// nothing but the enrollment. Nil falls back to the target's own scheme.
	Transport func(name, resolved string) (scheme, detail string)
}

func (s Settings) List(context.Context) ([]*resource.Connection, error) {
	c := s.Config.Connections
	if c == nil {
		return nil, nil
	}
	preferred := c.DefaultName()
	out := make([]*resource.Connection, 0, len(c.Entries))
	for _, name := range c.Names() {
		entry := c.Entries[name]
		resolved := entry.Resolve(s.State).Target
		scheme := ""
		if s.Transport != nil {
			scheme, _ = s.Transport(name, resolved)
		}
		if scheme == "" {
			e, err := transport.ParseEndpoint(resolved)
			if err == nil {
				scheme = e.Scheme
			}
		}
		// The id is this catalog's address for the row, derived from the name so
		// that it survives a restart and an edit elsewhere in the file. It is
		// not an identity of the installation reached: two clients that both
		// call something "box" derive the same id while reaching different
		// machines, and which machine a row reaches is the target's business.
		// That is also why the name may stay what a person typed -- addressing
		// goes through the id, so a name is free to be display text.
		out = append(out, resource.Connection_builder{
			Id:   resourceid.Bytes(connectionDomain, name),
			Name: name, Target: entry.Target, Transport: scheme,
			IsDefault: name == preferred, ReadOnly: true,
		}.Build())
	}
	return out, nil
}

// Resolve finds the connection a handle names. A handle is either the name a
// person reads or the id the catalog addresses it by, which is the same rule
// the browser already applies to a /c/ path segment: `@alias` is a name, and
// anything else is an id. The two forms exist because a name is free to be
// display text -- settings.jsonc allows upper case and underscores that a URL
// path segment does not -- so the id is what survives being put in an address.
//
// Nil when nothing matches. A caller that cannot proceed without a connection
// says so itself; this only answers which one was meant.
func Resolve(items []*resource.Connection, handle string) *resource.Connection {
	if handle == "" {
		return nil
	}
	if name, ok := strings.CutPrefix(handle, "@"); ok {
		return byName(items, name)
	}
	if id, err := uuid.Parse(handle); err == nil {
		for _, item := range items {
			if len(item.GetId()) == len(id) && uuid.UUID(item.GetId()) == id {
				return item
			}
		}
		// A well-formed id that names nothing is not then tried as a name: it
		// would turn a stale address into a different connection.
		return nil
	}
	return byName(items, handle)
}

func byName(items []*resource.Connection, name string) *resource.Connection {
	for _, item := range items {
		if item.GetName() == name {
			return item
		}
	}
	return nil
}

// Remote is another gateway this one fronts. The browser reaches it at this
// gateway's origin under the connection prefix, and the session for it is held
// here rather than handed to the browser -- two gateways' cookies could not
// live in one browser origin anyway, since both are named `__Host-cxz` and a
// `__Host-` cookie must have Path=/.
type Remote struct {
	Name string
	// ID is the remote's own connection id where it is known, so one
	// installation keeps one id wherever it appears. Zero derives the same id
	// the remote would report for itself, from its origin.
	ID uuid.UUID
	// Origin is the gateway reached, and what the row reports as its target.
	Origin string
	// TokenFile is read to sign in to that gateway. It never appears in a row:
	// a catalog is published to a browser, and the list does not say secrets.
	// For an attached remote it is instead the credential the remote presents
	// when it attaches.
	TokenFile string
	// Attach is a remote this gateway cannot dial: it dials in and is served
	// over the connection it opened. It has no Origin.
	Attach bool
	// Node is an attached remote somebody registered on the hub. Its name is its
	// owner's and not the hub's, so what tells it apart is its ID.
	Node bool
}

// Target is what a row reports the remote is reached at.
func (r Remote) Target() string {
	if r.Node {
		return "attach://" + r.ID.String()
	}
	if r.Attach {
		return "attach://" + r.Name
	}
	return r.Origin
}

// Hub is the catalog of a gateway that fronts itself and others. Self is first
// and is the default, so a client that knows nothing of connections keeps
// reaching the installation it was served from.
type Hub struct {
	Self    Origin
	Remotes []Remote
	// SignInOnly is a hub asked by somebody who may not use its own
	// installation, or who is nobody yet. Its row then says "hub" instead of
	// "origin": an origin to sign in at, not an installation behind it.
	SignInOnly bool
}

func (h Hub) List(ctx context.Context) ([]*resource.Connection, error) {
	out, err := h.Self.List(ctx)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, row := range out {
		taken[row.GetName()] = true
		if h.SignInOnly {
			row.SetTransport("hub")
		}
	}
	for _, r := range h.Remotes {
		if r.Name == "" || taken[r.Name] {
			// A name collides with this gateway's own or with an earlier
			// remote. Refusing the whole catalog would take the working
			// connections down with the misconfigured one; the gateway's own
			// row is the one that must survive.
			continue
		}
		taken[r.Name] = true
		id := r.ID
		if id == uuid.Nil {
			id = uuid.NewSHA1(uuid.NameSpaceURL, []byte(r.Target()))
		}
		out = append(out, resource.Connection_builder{
			Id: id[:], Name: r.Name, Target: r.Target(),
			// Reached through this gateway rather than by the browser itself.
			Transport: "gateway", ReadOnly: true,
		}.Build())
	}
	return out, nil
}

// name is what a handle may be when it is a name rather than an id. It is the
// rule a URL path segment allows, which is stricter than what settings.jsonc
// allows a connection to be called -- that is why a connection is addressed by
// id, so a name is free to be display text. A name that can be a path is
// usable both ways; one that cannot is reachable by id only, and a gateway
// fronting it has to be told a name it can put in a path.
var name = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Addressable reports a name a gateway can carry in a path.
func Addressable(v string) bool { return name.MatchString(v) }
