package webui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hubstore"
)

const (
	nodesPath = "/hub/nodes"
	// maxUserNodes also bounds the join tokens somebody can have outstanding,
	// since a node has one at most.
	maxUserNodes = 64
)

// nodeRemote is the connection a node is. What the store says of it decides who
// it belongs to; what is here is where it attaches.
func nodeRemote(n hubstore.Node) (*remote, error) {
	r, err := newRemote(connectioncatalog.Remote{Name: n.Name, ID: n.ID, Attach: true, Node: true}, connectionPrefix+n.ID.String())
	if err != nil {
		return nil, err
	}
	r.owner, r.created = n.Owner, n.Created
	r.joined.Store(!n.Joined.IsZero())
	return r, nil
}

// load puts the nodes the store has into the registry, none of them attached.
func (h *hub) load(ctx context.Context, store *hubstore.Store) error {
	nodes, err := store.Nodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		r, err := nodeRemote(n)
		if err != nil {
			return err
		}
		h.putNode(r)
	}
	return nil
}

func (h *hub) putNode(r *remote) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nodes[r.ID] = r
}

func (h *hub) node(id uuid.UUID) *remote {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.nodes[id]
}

func (h *hub) removeNode(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.nodes, id)
}

// nodesOf answers a user's nodes, the earliest first.
func (h *hub) nodesOf(owner uuid.UUID) []*remote {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*remote
	for _, r := range h.nodes {
		if r.owner == owner {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b *remote) int {
		return cmp.Or(a.created.Compare(b.created), cmp.Compare(a.ID.String(), b.ID.String()))
	})
	return out
}

// allNodes answers everybody's, the earliest first.
func (h *hub) allNodes() []*remote {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := slices.Collect(maps.Values(h.nodes))
	slices.SortFunc(out, func(a, b *remote) int {
		return cmp.Or(a.created.Compare(b.created), cmp.Compare(a.ID.String(), b.ID.String()))
	})
	return out
}

// rows is what the list says of nodes, all at one moment. Names that are changed
// one after the other could otherwise be read as one and the same, and the list
// leaves out the second of two connections of one name.
func (h *hub) rows(nodes []*remote) []connectioncatalog.Remote {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []connectioncatalog.Remote
	for _, r := range nodes {
		row := r.Remote
		row.Name = r.Name()
		out = append(out, row)
	}
	return out
}

func (h *hub) renameNode(r *remote, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r.called.Store(&name)
}

// attachNode makes a connection the node's attachment, if the credential it
// came with is still the node's. Removing a node and joining again take the
// credential away first and [remote.drop] what is attached second, so holding
// the same lock over both steps here leaves nothing attached by an old one. It is
// the same with suspending its owner. The worker that brings it things is told
// of the attachment before it can be dropped again.
func (h *hub) attachNode(ctx context.Context, r *remote, credential string, conn net.Conn) error {
	r.attaching.Lock()
	defer r.attaching.Unlock()
	if h.suspension(r.owner) != "" {
		conn.Close()
		return errSuspended
	}
	if err := h.store.Attached(ctx, r.ID, credential); err != nil {
		conn.Close()
		return err
	}
	if err := r.slot.Attach(conn); err != nil {
		return err
	}
	h.mirror.attached(r)
	h.updates.attached(r)
	return nil
}

// drop ends the node's attachment and every stream over it.
func (r *remote) drop() {
	r.attaching.Lock()
	defer r.attaching.Unlock()
	r.slot.Close()
	r.forget()
}

type nodeView struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	State        string     `json:"state"`
	Created      time.Time  `json:"date_created"`
	Joined       *time.Time `json:"date_joined,omitempty"`
	LastAttached *time.Time `json:"date_last_attached,omitempty"`
	Owner        *ownerView `json:"owner,omitempty"`
	// KeptAccounts are the profile keys of the accounts there that this hub keeps
	// for the one who asks. An account of the node's own may have the same key as
	// another node's, so only this says which are one account. It is absent from
	// others' nodes and never null in one's own.
	KeptAccounts *[]string `json:"kept_accounts,omitempty"`
}

type ownerView struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	// Name is what to call somebody of whom no email is known. The user of the
	// access token has neither.
	Name string `json:"name,omitempty"`
}

func (a *browserAuth) viewNode(n hubstore.Node) nodeView {
	v := nodeView{ID: n.ID, Name: n.Name, State: "pending", Created: n.Created}
	if !n.Joined.IsZero() {
		v.State, v.Joined = "detached", &n.Joined
		if r := a.hub.node(n.ID); r != nil && r.slot.Attached() {
			v.State = "attached"
		}
	}
	if a.hub.suspension(n.Owner) != "" {
		v.State = "suspended"
	}
	if !n.LastAttached.IsZero() {
		v.LastAttached = &n.LastAttached
	}
	return v
}

type issuedToken struct {
	JoinToken string    `json:"join_token"`
	Expires   time.Time `json:"expires"`
}

// serveNodes is how a signed-in user manages their nodes. A node of somebody
// else is answered as one that does not exist.
func (a *browserAuth) serveNodes(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	rest := strings.TrimPrefix(r.URL.Path, nodesPath)
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			a.listNodes(w, r, user)
		case http.MethodPost:
			a.createNode(w, r, user)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	handle, action, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	id, err := uuid.Parse(handle)
	node := a.hub.node(id)
	if err != nil || node == nil || (node.owner != user.ID && !user.Admin) || (action != "" && action != "join-token") {
		http.Error(w, "no such node", http.StatusNotFound)
		return
	}
	switch {
	case action == "" && r.Method == http.MethodDelete:
		a.deleteNode(w, r, user, node)
	case action == "" && r.Method == http.MethodPatch:
		if node.owner != user.ID {
			http.Error(w, "only a node's owner may rename it", http.StatusForbidden)
			return
		}
		a.renameNode(w, r, user, node)
	case action == "join-token" && r.Method == http.MethodPost:
		if node.owner != user.ID {
			http.Error(w, "only a node's owner may join it again", http.StatusForbidden)
			return
		}
		a.reissue(w, r, node)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// owners is what an administrator is told of whose nodes there are.
func (a *browserAuth) owners(ctx context.Context) (map[uuid.UUID]*ownerView, error) {
	users, err := a.members.store.Users(ctx)
	owners := map[uuid.UUID]*ownerView{}
	for _, u := range users {
		owners[u.ID] = &ownerView{ID: u.ID, Email: u.Email}
		if u.Email == "" && u.ID != hubstore.LocalOwner {
			owners[u.ID].Name = cmp.Or(u.Name, u.ID.String())
		}
	}
	return owners, err
}

func (a *browserAuth) listNodes(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	all := r.URL.Query().Get("all") == "true"
	if all && !user.Admin {
		http.Error(w, "only an administrator of this hub may list everybody's nodes", http.StatusForbidden)
		return
	}
	nodes, err := a.members.store.Nodes(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	owners := map[uuid.UUID]*ownerView{}
	if all {
		if owners, err = a.owners(r.Context()); err != nil {
			unavailable(w, err)
			return
		}
	}
	kept, err := a.keptAccounts(r, user)
	if err != nil {
		unavailable(w, err)
		return
	}
	out := []nodeView{}
	for _, n := range nodes {
		if (!all && n.Owner != user.ID) || (user.NodeScope != uuid.Nil && user.NodeScope != n.ID) {
			continue
		}
		v := a.viewNode(n)
		if n.Owner == user.ID {
			keys := append([]string{}, kept[n.ID]...)
			v.KeptAccounts = &keys
		}
		if all {
			v.Owner = cmp.Or(owners[n.Owner], &ownerView{ID: n.Owner})
		}
		out = append(out, v)
	}
	writeJSON(w, map[string]any{"nodes": out})
}

// readNodeName reads the name a request gives a node, or answers what is wrong
// with it.
func readNodeName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req struct {
		Name string `json:"name"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil {
		http.Error(w, "a node needs a name", http.StatusBadRequest)
		return "", false
	}
	if !connectioncatalog.Addressable(req.Name) {
		http.Error(w, "a node's name is 1-40 lowercase letters, digits or hyphens and starts with a letter or digit", http.StatusBadRequest)
		return "", false
	}
	return req.Name, true
}

// taken reports a name that a node of somebody who has these others cannot have.
func (a *browserAuth) taken(name string, others []*remote) bool {
	// Every user can reach the hub's own name, and an administrator the
	// configured ones: a node must not be hidden behind either.
	reserved := cmp.Or(a.members.catalog.Self.Alias, connectioncatalog.DefaultAlias)
	return name == reserved || a.hub.find(name) != nil || slices.ContainsFunc(others, func(n *remote) bool { return n.Name() == name })
}

func (a *browserAuth) createNode(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	name, ok := readNodeName(w, r)
	if !ok {
		return
	}
	a.hub.changing.Lock()
	defer a.hub.changing.Unlock()
	own := a.hub.nodesOf(user.ID)
	if a.taken(name, own) {
		http.Error(w, "that name is taken", http.StatusConflict)
		return
	}
	if len(own) >= maxUserNodes {
		http.Error(w, "too many nodes; remove one first", http.StatusConflict)
		return
	}
	node, token, expires, err := a.members.store.CreateNode(r.Context(), user.ID, name)
	if err != nil {
		unavailable(w, err)
		return
	}
	entry, err := nodeRemote(node)
	if err != nil {
		unavailable(w, err)
		return
	}
	a.hub.putNode(entry)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, struct {
		nodeView
		issuedToken
	}{a.viewNode(node), issuedToken{token, expires}})
}

// renameNode changes what a node is called, and nothing that is under way: the
// remote stays the one it is, with its attachment and the worker that brings it
// skills and accounts.
func (a *browserAuth) renameNode(w http.ResponseWriter, r *http.Request, user hubstore.User, node *remote) {
	name, ok := readNodeName(w, r)
	if !ok {
		return
	}
	a.hub.changing.Lock()
	defer a.hub.changing.Unlock()
	others := slices.DeleteFunc(a.hub.nodesOf(user.ID), func(n *remote) bool { return n == node })
	if a.taken(name, others) {
		http.Error(w, "that name is taken", http.StatusConflict)
		return
	}
	// Not to be given up on halfway because the browser left: the store could
	// have the new name by then, and the hub go on with the old one.
	renamed, err := a.members.store.RenameNode(context.WithoutCancel(r.Context()), node.ID, name)
	if errors.Is(err, hubstore.ErrNoNode) {
		http.Error(w, "no such node", http.StatusNotFound)
		return
	}
	if err != nil {
		unavailable(w, err)
		return
	}
	a.hub.renameNode(node, name)
	writeJSON(w, a.viewNode(renamed))
}

func (a *browserAuth) reissue(w http.ResponseWriter, r *http.Request, node *remote) {
	token, expires, err := a.members.store.IssueJoinToken(r.Context(), node.ID)
	if errors.Is(err, hubstore.ErrNoNode) {
		http.Error(w, "no such node", http.StatusNotFound)
		return
	}
	if err != nil {
		unavailable(w, err)
		return
	}
	writeJSON(w, issuedToken{token, expires})
}

func (a *browserAuth) deleteNode(w http.ResponseWriter, r *http.Request, user hubstore.User, node *remote) {
	a.hub.changing.Lock()
	err := a.members.store.DeleteNode(r.Context(), node.ID)
	if err == nil {
		a.hub.removeNode(node.ID)
	}
	a.hub.changing.Unlock()
	if errors.Is(err, hubstore.ErrNoNode) {
		http.Error(w, "no such node", http.StatusNotFound)
		return
	}
	if err != nil {
		unavailable(w, err)
		return
	}
	log.Printf("cxz web: node %s of user %s removed by user %s from %s", node.ID, node.owner, user.ID, r.RemoteAddr)
	node.drop()
	w.WriteHeader(http.StatusNoContent)
}

// join exchanges a join token for a node's attach credential. The caller is a
// gateway and not a browser: it has no origin and no session, and the token is
// all it is known by. Every refusal is the same.
func (a *browserAuth) join(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	m := a.members
	if m.joins.blocked(r) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "too many failed joins; wait a minute", http.StatusTooManyRequests)
		return
	}
	token := attach.Bearer(r)
	a.hub.changing.Lock()
	// Asked before it is redeemed, so that the token is still good, and the
	// credential the node has still its own, once its owner is admitted again.
	node, err := m.store.NodeByJoinToken(r.Context(), token)
	if why := a.hub.suspension(node.Owner); err == nil && why != "" {
		a.hub.changing.Unlock()
		refuseSuspended(w, r, node.ID, "join", why)
		return
	}
	var credential string
	if err == nil {
		node, credential, err = m.store.Redeem(r.Context(), token)
	}
	entry := a.hub.node(node.ID)
	if err == nil && entry != nil {
		entry.joined.Store(true)
	}
	a.hub.changing.Unlock()
	if errors.Is(err, hubstore.ErrJoinRefused) {
		m.joins.add(r)
		http.Error(w, "join token refused", http.StatusUnauthorized)
		return
	}
	if err != nil {
		unavailable(w, err)
		return
	}
	if entry != nil {
		entry.drop()
	}
	log.Printf("cxz web: node %s joined from %s", node.ID, r.RemoteAddr)
	writeJSON(w, attach.Joined{ID: node.ID.String(), Name: node.Name, Token: credential})
}

func unavailable(w http.ResponseWriter, err error) {
	log.Printf("cxz web: %v", err)
	http.Error(w, "the hub's store is unavailable", http.StatusServiceUnavailable)
}
