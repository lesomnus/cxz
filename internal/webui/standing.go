package webui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/hubstore"
)

var errSuspended = errors.New("its owner is no longer admitted to this hub")

// At startup a node can attach only once its owner is admitted.
func (a *browserAuth) recheck(ctx context.Context) error {
	users, err := a.members.store.Users(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if _, err := a.members.permissions(ctx, u.ID, time.Now()); err != nil {
			a.suspend(u.ID, err)
		}
	}
	return nil
}

func (a *browserAuth) signIn(w http.ResponseWriter, r *http.Request, claim hubstore.SignIn) (hubstore.User, *refusal) {
	if d := a.members.directory; d != nil && claim.ID != hubstore.LocalOwner {
		unlock := d.lock(claim.ID)
		defer unlock()
		d.forget(claim.ID)
	}
	grants, err := a.members.permissions(r.Context(), claim.ID, claim.Issued)
	if errors.Is(err, errSuspended) {
		return hubstore.User{}, &refusal{http.StatusForbidden, "This account may not sign in to this hub.", err}
	}
	if err != nil {
		return hubstore.User{}, &refusal{http.StatusServiceUnavailable, "Cannot check this account with roster.", err}
	}
	user, err := a.members.store.SignIn(r.Context(), claim)
	if err != nil {
		log.Printf("cxz web: %v", err)
		return user, &refusal{http.StatusServiceUnavailable, "sign-in unavailable", err}
	}
	user.Admin = grants.Covers(adminMethod)
	a.hub.mu.Lock()
	delete(a.hub.suspended, user.ID)
	a.hub.mu.Unlock()
	return user, a.mint(w, r, user, grants)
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
