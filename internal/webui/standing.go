package webui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/hubstore"
)

// Somebody the hub knows may stop being let in: the configuration names them no
// more, or their provider says something else of them. They are suspended then.
// Nothing of theirs is deleted, and nothing says in the store that they are:
// that follows from what the store has of them and the configuration, so it is
// as current as both, and undone by either.

// errSuspended is a node whose owner may not sign in any more.
var errSuspended = errors.New("its owner is no longer admitted to this hub")

// refuses says why somebody the hub knows could not sign in today, as far as it
// can be told without them; "" is that they could. What it goes by is what the
// provider said when they last tried. So it does not see an account that was
// disabled, or whose address changed, since.
func (m *members) refuses(u hubstore.User) string {
	if u.Issuer == hubstore.TokenIssuer {
		if !m.config.TokenLogin {
			return "token_login is off"
		}
		return ""
	}
	if m.oidc == nil {
		return "no identity provider is configured"
	}
	if !m.oidc.issues(u.Issuer) {
		return "they signed in with another identity provider"
	}
	if refused := m.oidc.refuses(u.Email, u.EmailVerified); refused != nil {
		return refused.cause.Error()
	}
	return ""
}

// recheck suspends everybody who is not admitted any more, and nobody else. It
// is called with hub.changing held.
//
// Being suspended is known first and what they have open is ended second, and
// [hub.attachNode] looks again under the lock that [remote.drop] takes, so a
// gateway that is just attaching cannot slip in between.
func (a *browserAuth) recheck(ctx context.Context) error {
	users, err := a.members.store.Users(ctx)
	if err != nil {
		return fmt.Errorf("check who is admitted: %w", err)
	}
	next := map[uuid.UUID]string{}
	for _, u := range users {
		if why := a.members.refuses(u); why != "" {
			next[u.ID] = why
		}
	}
	a.hub.mu.Lock()
	before := a.hub.suspended
	a.hub.suspended = next
	a.hub.mu.Unlock()
	for id, why := range next {
		if _, known := before[id]; known {
			continue
		}
		a.endSessions(id)
		nodes := a.hub.nodesOf(id)
		for _, node := range nodes {
			node.drop()
		}
		log.Printf("cxz web: user %s is suspended with %d nodes: %s", id, len(nodes), why)
	}
	return nil
}

// signIn gives somebody who may sign in a session, and takes back that they were
// suspended if they were. It and [browserAuth.turnAway] are done one after the
// other, so that the last word about somebody is what holds.
func (a *browserAuth) signIn(w http.ResponseWriter, r *http.Request, claim hubstore.SignIn) (hubstore.User, *refusal) {
	a.hub.changing.Lock()
	defer a.hub.changing.Unlock()
	user, err := a.members.store.SignIn(context.WithoutCancel(r.Context()), claim)
	if err != nil {
		log.Printf("cxz web: %v", err)
		return user, &refusal{http.StatusServiceUnavailable, "sign-in unavailable", err}
	}
	a.hub.mu.Lock()
	_, suspended := a.hub.suspended[user.ID]
	delete(a.hub.suspended, user.ID)
	a.hub.mu.Unlock()
	if suspended {
		log.Printf("cxz web: user %s is admitted again", user.ID)
	}
	return user, a.mint(w, r, user)
}

// turnAway takes note of a sign-in that was refused though it is known whose it
// was. If the hub knew them, what the provider says now replaces what it said
// before. The person has left with the refusal, so it does not depend on them
// staying.
func (a *browserAuth) turnAway(r *http.Request, claim hubstore.SignIn) {
	ctx := context.WithoutCancel(r.Context())
	a.hub.changing.Lock()
	defer a.hub.changing.Unlock()
	err := a.members.store.Refused(ctx, claim)
	if err == nil {
		err = a.recheck(ctx)
	}
	if err != nil {
		log.Printf("cxz web: a refused sign-in changed nothing: %v", err)
	}
}

// endSessions ends every session of a user, and the streams open under them or
// under an access token of theirs.
func (a *browserAuth) endSessions(user uuid.UUID) {
	a.members.uses.end(func(u *tokenUse) bool { return u.user == user })
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, s := range a.sessions {
		if s.user.ID == user {
			a.revoke(k)
		}
	}
}

// suspension is why a user's nodes are refused, "" when they are not.
func (h *hub) suspension(user uuid.UUID) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.suspended[user]
}

// refuseSuspended answers a gateway whose node's owner is suspended. It showed a
// credential of the node's, so it is told the reason nobody else is.
func refuseSuspended(w http.ResponseWriter, r *http.Request, node uuid.UUID, what, why string) {
	log.Printf("cxz web: node %s: refused to %s from %s: %v (%s)", node, what, r.RemoteAddr, errSuspended, why)
	http.Error(w, "this node is suspended: "+errSuspended.Error(), http.StatusForbidden)
}
