package webui

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
)

const (
	accountsPath = "/hub/accounts"
	// maxAccountDesc is how much may be said of an account. A node has no limit.
	maxAccountDesc = 2000
)

// accountView is an account of the user's. Which provider account it is pinned to
// is not told, only that it is.
type accountView struct {
	Key         string    `json:"key"`
	Alias       string    `json:"alias"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Agent       string    `json:"agent"`
	AuthBackend string    `json:"auth_backend"`
	Pinned      bool      `json:"pinned"`
	Updated     time.Time `json:"date_updated"`
	// Erased is one that was removed here. The nodes listed still have theirs.
	Erased bool              `json:"erased,omitempty"`
	Nodes  []accountNodeView `json:"nodes"`
}

// accountNodeView is one account at one node. Status is synced, retired, excluded,
// pending, conflict, kept, failed, needs_update or detached; the last is one the
// node is to be brought or told of once it attaches.
type accountNodeView struct {
	Node   uuid.UUID `json:"node"`
	Status string    `json:"status"`
	Error  string    `json:"error,omitempty"`
	// Excluded is the owner's word that it is not to be used there, whatever has
	// become of it so far.
	Excluded bool `json:"excluded,omitempty"`
	// Reason is what a conflict is about: "changed" there, an "alias" that another
	// account of the node's has, or a "kind" that is another agent or backend.
	Reason string `json:"reason,omitempty"`
	// Held is what the node has instead, of a changed one.
	Held *heldAccountView `json:"held,omitempty"`
	// Login is ready, login_required, session_scoped or busy, and absent while it
	// is not known.
	Login string `json:"login,omitempty"`
}

type heldAccountView struct {
	Alias       string `json:"alias"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Agent       string `json:"agent"`
	AuthBackend string `json:"auth_backend"`
	Retired     bool   `json:"retired,omitempty"`
	Pinned      bool   `json:"pinned"`
}

func viewHeldAccount(v hubstore.AccountState) heldAccountView {
	return heldAccountView{v.Alias, v.Name, v.Desc, v.Agent, v.AuthBackend, v.Retired, v.LoginIdentity != ""}
}

// accountHostView is a node as far as accounts go. Local are the accounts only it
// has, which are told of while it is attached.
type accountHostView struct {
	ID       uuid.UUID          `json:"id"`
	Name     string             `json:"name"`
	Attached bool               `json:"attached"`
	Outdated bool               `json:"needs_update,omitempty"`
	Error    string             `json:"error,omitempty"`
	Local    []localAccountView `json:"local"`
}

type localAccountView struct {
	Key string `json:"key"`
	heldAccountView
}

// serveAccounts is how a signed-in user manages the accounts this hub keeps for
// them and brings to their nodes, as [browserAuth.serveSkills] is for skills. An
// account is addressed by its profile key, which is the one thing about it that
// never changes.
func (a *browserAuth) serveAccounts(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	key, action, nested := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, accountsPath), "/"), "/")
	store := a.members.store
	if key == "" && !nested {
		switch r.Method {
		case http.MethodGet:
			a.listAccounts(w, r, user)
		case http.MethodPost:
			a.addAccount(w, r, user)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	if accounts.ValidateProfileKey(key) != nil {
		http.Error(w, "no such account", http.StatusNotFound)
		return
	}
	switch at := r.Method + " " + action; {
	case at == "PATCH " && !nested:
		a.patchAccount(w, r, user, key)
	case at == "DELETE " && !nested:
		a.changedAccount(w, user, store.EraseAccount(r.Context(), user.ID, key))
	case at == "POST restore":
		a.changedAccount(w, user, store.RestoreAccount(r.Context(), user.ID, key))
	case at == "POST resolve":
		a.resolveAccount(w, r, user, key)
	case at == "POST exclude":
		a.excludeAccount(w, r, user, key)
	case at == "POST adopt":
		a.adoptAccount(w, r, user, key)
	case nested && action != "restore" && action != "resolve" && action != "exclude" && action != "adopt":
		http.Error(w, "no such account", http.StatusNotFound)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// changedAccount answers a change to a user's accounts, and has their nodes
// follow.
func (a *browserAuth) changedAccount(w http.ResponseWriter, user hubstore.User, err error) {
	if err != nil {
		refuseAccount(w, err)
		return
	}
	a.hub.mirror.changed(user.ID)
	w.WriteHeader(http.StatusNoContent)
}

func refuseAccount(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, hubstore.ErrNoAccount):
		http.Error(w, "no such account", http.StatusNotFound)
	case errors.Is(err, hubstore.ErrNoNode):
		http.Error(w, "no such node", http.StatusNotFound)
	case errors.Is(err, hubstore.ErrNoConflict):
		http.Error(w, "there is no conflict to resolve at that node", http.StatusConflict)
	case errors.Is(err, hubstore.ErrAliasTaken):
		http.Error(w, "another account of yours has that alias; rename one of them first, and if it is a removed one restoring it may be what you want", http.StatusConflict)
	case errors.Is(err, hubstore.ErrAccountExists):
		http.Error(w, "the hub already has this account", http.StatusConflict)
	case errors.Is(err, hubstore.ErrAnotherAccount):
		http.Error(w, "the hub remembers an account of another agent or backend under the same profile key", http.StatusConflict)
	case errors.Is(err, hubstore.ErrAccountLimit):
		http.Error(w, fmt.Sprintf("no room for it; one person has at most %d accounts", hubstore.MaxAccounts), http.StatusConflict)
	default:
		unavailable(w, err)
	}
}

func decodeAccountRequest(w http.ResponseWriter, r *http.Request, into any) bool {
	return decodeRequest(w, r, 16<<10, "that is too much for an account", into)
}

// checkAccountText holds a name and a description to what every node takes; the
// rule for names is that of server/lifecycle.
func checkAccountText(name, desc *string) error {
	if name != nil && (len(*name) > 200 || strings.TrimSpace(*name) == "" || strings.ContainsAny(*name, "\r\n\t\x00")) {
		return errors.New("a name is 1 to 200 bytes on one line")
	}
	if desc != nil && (len(*desc) > maxAccountDesc || !utf8.ValidString(*desc) || strings.ContainsRune(*desc, 0)) {
		return fmt.Errorf("a description is at most %d bytes", maxAccountDesc)
	}
	return nil
}

func (a *browserAuth) addAccount(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	var req struct {
		Alias       string `json:"alias"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Agent       string `json:"agent"`
		AuthBackend string `json:"auth_backend"`
	}
	if !decodeAccountRequest(w, r, &req) {
		return
	}
	if req.Name == "" {
		req.Name = req.Alias
	}
	err := accounts.Validate(req.Alias, req.Agent)
	if err == nil {
		err = checkAccountText(&req.Name, &req.Description)
	}
	var backend accounts.Backend
	if err == nil {
		backend, err = accounts.Select(req.Agent, req.AuthBackend)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v, err := a.members.store.AddAccount(r.Context(), user.ID, hubstore.Account{Alias: req.Alias, Name: req.Name, Desc: req.Description, Agent: req.Agent, AuthBackend: backend.Info().ID})
	if err != nil {
		refuseAccount(w, err)
		return
	}
	a.hub.mirror.changed(user.ID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]string{"key": v.Key})
}

func (a *browserAuth) patchAccount(w http.ResponseWriter, r *http.Request, user hubstore.User, key string) {
	var req struct {
		Alias       *string `json:"alias"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Unpin       bool    `json:"unpin"`
	}
	if !decodeAccountRequest(w, r, &req) {
		return
	}
	err := checkAccountText(req.Name, req.Description)
	if err == nil && req.Alias != nil {
		// The agent is not at stake, and never changes.
		err = accounts.Validate(*req.Alias, "claude")
	}
	if err == nil && req.Alias == nil && req.Name == nil && req.Description == nil && !req.Unpin {
		err = errors.New("say what to change")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_, err = a.members.store.PatchAccount(r.Context(), user.ID, key, hubstore.AccountPatch{Alias: req.Alias, Name: req.Name, Desc: req.Description, Unpin: req.Unpin})
	a.changedAccount(w, user, err)
}

func (a *browserAuth) resolveAccount(w http.ResponseWriter, r *http.Request, user hubstore.User, key string) {
	var req struct {
		Node uuid.UUID `json:"node"`
		// Use is whose version stays at the node: "hub" or "node".
		Use string `json:"use"`
	}
	if !decodeAccountRequest(w, r, &req) {
		return
	}
	if req.Use != "hub" && req.Use != "node" {
		http.Error(w, `use the version of the "hub" or of the "node"`, http.StatusBadRequest)
		return
	}
	node := a.ownNode(w, user, req.Node)
	if node == nil {
		return
	}
	all, known, err := a.accountsOf(r, user)
	if err != nil {
		unavailable(w, err)
		return
	}
	for _, v := range all {
		if v.Key != key || req.Use == "node" {
			continue
		}
		switch st := known[accountAt{node.ID, v.ID}]; conflictOver(v, st) {
		case "alias":
			http.Error(w, "another account on the node has that alias, and the hub does not rename it; rename one of the two, or do not use this one there", http.StatusConflict)
			return
		case "kind":
			http.Error(w, "the node's account is of another agent or backend, which cannot be changed", http.StatusConflict)
			return
		}
	}
	a.changedAccount(w, user, a.members.store.DecideNodeAccount(r.Context(), user.ID, node.ID, key, req.Use == "node"))
}

func (a *browserAuth) excludeAccount(w http.ResponseWriter, r *http.Request, user hubstore.User, key string) {
	var req struct {
		Node     uuid.UUID `json:"node"`
		Excluded *bool     `json:"excluded"`
	}
	if !decodeAccountRequest(w, r, &req) {
		return
	}
	if req.Excluded == nil {
		http.Error(w, "say whether it is excluded", http.StatusBadRequest)
		return
	}
	if node := a.ownNode(w, user, req.Node); node != nil {
		a.changedAccount(w, user, a.members.store.ExcludeNodeAccount(r.Context(), user.ID, node.ID, key, *req.Excluded))
	}
}

// adoptAccount keeps at the hub what so far only one node has. The node's own
// profile key becomes the hub's, so nothing at all is done to the account there,
// and other nodes get one with the same id.
func (a *browserAuth) adoptAccount(w http.ResponseWriter, r *http.Request, user hubstore.User, key string) {
	var req struct {
		Node uuid.UUID `json:"node"`
	}
	if !decodeAccountRequest(w, r, &req) {
		return
	}
	node := a.ownNode(w, user, req.Node)
	if node == nil {
		return
	}
	if node.detached() {
		node.unreachable(w, attach.ErrNotAttached)
		return
	}
	holds, err := newNodeAccountsClient(node).list(r.Context())
	switch {
	case errors.Is(err, attach.ErrNotAttached):
		node.unreachable(w, attach.ErrNotAttached)
		return
	case connect.CodeOf(err) == connect.CodeUnimplemented:
		http.Error(w, "the node needs an update of cxz before the hub can keep its accounts", http.StatusConflict)
		return
	case err != nil:
		http.Error(w, "the node did not tell its accounts: "+brief(err), http.StatusBadGateway)
		return
	}
	for _, v := range holds {
		if v.GetProfileKey() == key {
			_, err := a.members.store.AdoptAccount(r.Context(), user.ID, node.ID, key, heldAccount{Account: v}.state())
			a.changedAccount(w, user, err)
			return
		}
	}
	http.Error(w, "the node has no such account", http.StatusNotFound)
}

type accountAt struct{ node, account uuid.UUID }

func (a *browserAuth) accountsOf(r *http.Request, user hubstore.User) ([]hubstore.Account, map[accountAt]hubstore.NodeAccount, error) {
	all, err := a.members.store.Accounts(r.Context(), user.ID)
	if err != nil {
		return nil, nil, err
	}
	records, err := a.members.store.NodeAccounts(r.Context(), user.ID)
	if err != nil {
		return nil, nil, err
	}
	known := map[accountAt]hubstore.NodeAccount{}
	for _, st := range records {
		known[accountAt{st.Node, st.Account}] = st
	}
	return all, known, nil
}

// keptAccounts is, for each of the user's nodes, the keys of the accounts there
// that are the hub's. One that stands against the hub's without ever having come
// from it is the node's own.
func (a *browserAuth) keptAccounts(r *http.Request, user hubstore.User) (map[uuid.UUID][]string, error) {
	all, known, err := a.accountsOf(r, user)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]hubstore.Account{}
	for _, v := range all {
		byID[v.ID] = v
	}
	out := map[uuid.UUID][]string{}
	for at, st := range known {
		if v, ok := byID[at.account]; ok && remembered(st) && conflictOver(v, st) != "kind" {
			out[at.node] = append(out[at.node], v.Key)
		}
	}
	for _, keys := range out {
		slices.Sort(keys)
	}
	return out, nil
}

func (a *browserAuth) listAccounts(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	// The reports are read before the store. An account is in the store before it
	// is on any node, so one the hub just brought is not told as the node's own.
	hosts := []accountHostView{}
	reports := map[uuid.UUID]accountReport{}
	for _, node := range a.hub.nodesOf(user.ID) {
		if !node.joined.Load() {
			continue
		}
		report, attached := a.hub.mirror.accounts(node.ID)
		hosts = append(hosts, accountHostView{ID: node.ID, Name: node.Name(), Attached: attached, Outdated: report.outdated, Error: report.err, Local: []localAccountView{}})
		reports[node.ID] = report
	}
	all, known, err := a.accountsOf(r, user)
	if err != nil {
		unavailable(w, err)
		return
	}
	out := []accountView{}
	byKey := map[string]hubstore.Account{}
	for _, v := range all {
		byKey[v.Key] = v
		view := accountView{Key: v.Key, Alias: v.Alias, Name: v.Name, Description: v.Desc, Agent: v.Agent, AuthBackend: v.AuthBackend, Pinned: v.LoginIdentity != "", Updated: v.Updated, Erased: !v.Erased.IsZero(), Nodes: []accountNodeView{}}
		for _, host := range hosts {
			st := known[accountAt{host.ID, v.ID}]
			if !view.Erased || remembered(st) {
				view.Nodes = append(view.Nodes, viewNodeAccount(v, st, host, reports[host.ID]))
			}
		}
		out = append(out, view)
	}
	for i := range hosts {
		for _, v := range reports[hosts[i].ID].holds {
			hubs, ok := byKey[v.GetProfileKey()]
			if ok && (hubs.Erased.IsZero() || remembered(known[accountAt{hosts[i].ID, hubs.ID}])) {
				continue
			}
			hosts[i].Local = append(hosts[i].Local, localAccountView{v.GetProfileKey(), viewHeldAccount(v.state())})
		}
	}
	writeJSON(w, map[string]any{"accounts": out, "nodes": hosts})
}

// remembered reports whether a node has something of the hub's under a removed
// account. If not, what it has by that key is its own.
func remembered(st hubstore.NodeAccount) bool {
	return st.Given() && st.Status != hubstore.StatusKept
}

// conflictOver says what a conflict is about, and "" when there is none.
func conflictOver(v hubstore.Account, st hubstore.NodeAccount) string {
	switch {
	case st.Status != hubstore.StatusConflict:
		return ""
	case st.Held == hubstore.AccountState{}, st.Held == st.Applied, st.Held == st.Offered:
		// What the node has of it is as the hub gave it, so it is not that.
		return "alias"
	case !accounts.SameAccount(st.Held.Agent, st.Held.AuthBackend, v.Agent, v.AuthBackend):
		return "kind"
	}
	return "changed"
}

// viewNodeAccount says where an account is at with a node, by the rules of
// [viewNodeSkill].
func viewNodeAccount(v hubstore.Account, st hubstore.NodeAccount, host accountHostView, report accountReport) accountNodeView {
	out := accountNodeView{Node: host.ID, Status: hubstore.StatusPending, Excluded: st.Excluded, Reason: conflictOver(v, st)}
	if out.Reason == "changed" || out.Reason == "kind" {
		held := viewHeldAccount(st.Held)
		out.Held = &held
	}
	asked := false
	for _, held := range report.holds {
		if held.GetProfileKey() == v.Key {
			out.Login, asked = held.login, held.asked
		}
	}
	settled := st.Status == hubstore.StatusSynced && st.Revision == v.Revision
	switch {
	case st.Status == hubstore.StatusConflict, st.Status == hubstore.StatusKept:
		out.Status = st.Status
	case st.Excluded && !st.Given():
		out.Status = "excluded"
	case host.Attached && report.outdated:
		out.Status = "needs_update"
	case settled && !v.Erased.IsZero():
		out.Status = "retired"
	case settled && st.Excluded:
		out.Status = "excluded"
	case settled && host.Attached && !asked && report.err == "":
		// It is there, and how it stands with its login is about to be known. Told
		// as settled already, nobody would look again soon.
	case settled:
		out.Status = st.Status
	case !host.Attached:
		out.Status = "detached"
	case st.Status == hubstore.StatusFailed && st.Revision == v.Revision, st.Status == hubstore.StatusPending && st.Error != "":
		out.Status, out.Error = hubstore.StatusFailed, st.Error
	case report.err != "":
		out.Status, out.Error = hubstore.StatusFailed, report.err
	}
	return out
}
