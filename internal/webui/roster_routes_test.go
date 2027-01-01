package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubtest"
	"github.com/lesomnus/cxz/internal/hubupdate"
)

func routeDirectory(t *testing.T, server *hubtest.Directory) *directory {
	t.Helper()
	d, err := openDirectory(Roster{Address: server.Address, Tenant: "test", Key: hubtest.AppKey, Insecure: true}, "", hubClient())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.conn.Close() })
	return d
}

func routeHub(t *testing.T) (*browserAuth, *hubtest.Directory) {
	t.Helper()
	store, err := hubstore.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := hubtest.New(t)
	m := &members{store: store, directory: routeDirectory(t, server)}
	return &browserAuth{hub: &hub{}, members: m, sessions: make(map[[32]byte]browserSession)}, server
}

// The browser bridges issue RPCs after the hub has resolved a node. Its
// owner needs every method the bridge will use, just as for a direct RPC.
func TestRosterGrantsOnBrowserBridges(t *testing.T) {
	a, server := routeHub(t)
	id := uuid.UUID(hubtest.ID("alice"))
	node := &remote{owner: id}
	node.Node = true
	node.joined.Store(true)
	ctx := context.WithValue(t.Context(), remoteKey{}, node)
	for _, tc := range []struct {
		method, path string
		need         []string
	}{
		{"GET", "/terminal/p", []string{"/cxz.ProjectService/Terminal"}},
		{"GET", "/login/session", []string{"/cxz.ProjectService/SessionLogin"}},
		{"GET", "/login/auxiliary", []string{"/cxz.ProjectService/AuxiliaryLogin"}},
		{"POST", "/editor/connect", []string{"/cxz.ProjectService/Get", "/cxz.ProjectService/Editor"}},
		{"GET", "/editor/p/", []string{"/cxz.ProjectService/EditorTunnel"}},
		{"POST", "/attachments/session", []string{"/cxz.SessionService/Upload"}},
		{"GET", "/rpc-stream/cxz.SessionService/Events", []string{"/cxz.SessionService/Events"}},
		{"POST", "/cxz.SessionService/Events", []string{"/cxz.SessionService/Events"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for missing := -1; missing < len(tc.need); missing++ {
				allow := []string{useMethod, nodesMethod}
				for i, method := range tc.need {
					if i != missing {
						allow = append(allow, method)
					}
				}
				server.Allow("alice", allow...)
				r := httptest.NewRequestWithContext(ctx, tc.method, tc.path, nil)
				login := httptest.NewRecorder()
				if _, refused := a.signIn(login, r, hubstore.SignIn{ID: id, Issued: time.Now()}); refused != nil {
					t.Fatal(refused)
				}
				r.AddCookie(login.Result().Cookies()[0])
				w := httptest.NewRecorder()
				a.serveMembers(w, r, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
				a.endSessions(id)
				want := http.StatusNoContent
				if missing >= 0 {
					want = http.StatusForbidden
				}
				if w.Code != want {
					t.Fatalf("with grants %v: got %d, want %d", allow, w.Code, want)
				}
			}
		})
	}
}

func TestRosterOutageLeavesUndeliveredUpdatePending(t *testing.T) {
	ctx := t.Context()
	a, server := routeHub(t)
	s := a.members.store
	person, err := s.SignIn(ctx, hubstore.SignIn{ID: uuid.UUID(hubtest.ID("alice"))})
	if err != nil {
		t.Fatal(err)
	}
	n, _, _, err := s.CreateNode(ctx, person.ID, "box")
	if err != nil {
		t.Fatal(err)
	}
	node := &remote{owner: person.ID}
	node.Node, node.ID = true, n.ID
	v := newUpdate(node, person, "latest", nodeVersion{})
	if err := s.AddUpdates(ctx, v); err != nil {
		t.Fatal(err)
	}

	server.Allow("alice", useMethod, updatesMethod)
	u := &updates{store: s, auth: a, hub: a.hub}
	a.members.directory.conn.Close()
	a.refreshMember(ctx, person.ID)
	if a.hub.suspension(person.ID) == "" {
		t.Fatal("the offline directory did not suspend this holder")
	}
	u.deliver(ctx, node, v, hubupdate.Status{})
	still, err := s.OpenUpdate(ctx, n.ID)
	if err != nil || still.State != updatePending || !still.Delivered.IsZero() || still.Reason != "" {
		t.Fatalf("an outage must leave the request pending: %+v %v", still, err)
	}

	a.members.directory = routeDirectory(t, server)
	a.refreshMember(ctx, person.ID)
	if ok, why := u.stillMay(ctx, v.Requester, node); !ok {
		t.Fatalf("permission was not restored: %q", why)
	}
	server.Allow("alice", useMethod)
	a.members.directory.forget(person.ID)
	u.deliver(ctx, node, v, hubupdate.Status{})
	refused, err := s.Update(ctx, v.ID)
	if err != nil || refused.State != updateRefused || refused.Code != hubupdate.Requester || refused.Reason != "update permission withdrawn" {
		t.Fatalf("a withdrawn grant must end the request: %+v %v", refused, err)
	}
}
