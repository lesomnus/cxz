package webui

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
	"github.com/lesomnus/roster/tenancy"
	"github.com/lesomnus/roster/terminal"
	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/internal/hubstore"
)

// Roster is the authority for one tenant of a multi-user hub. Key is the
// application's credential, never a key handed to a user.
type Roster struct {
	Address, Key, Tenant, App, Account string
	CA                                 []byte
	Insecure                           bool
	CLIClientID, Audience              string
}

const (
	rosterUnavailable = "roster is unavailable"
	useMethod         = "/cxz.Hub/Use"
	adminMethod       = "/cxz.Hub/Administer"
	nodesMethod       = "/cxz.Hub/Nodes"
	updatesMethod     = "/cxz.Hub/Updates"
)

func (c Roster) validate() error {
	host, port, err := net.SplitHostPort(c.Address)
	if err != nil || host == "" || port == "" || strings.ContainsAny(host, "/@?#") {
		return errors.New("identity roster address must be host:port")
	}
	if c.Insecure && (!Loopback(host) || len(c.CA) > 0) {
		return errors.New("identity roster insecure requires a loopback address without ca_file")
	}
	deployment := strings.HasPrefix(c.Key, rstr.PrefixDeployment) && c.Tenant != ""
	tenant := strings.HasPrefix(c.Key, rstr.PrefixTenant) && c.Tenant == ""
	if !deployment && !tenant {
		return errors.New("identity roster requires an app key and, for a deployment key, one tenant")
	}
	if c.Account != "" {
		u, err := url.Parse(c.Account)
		if err != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || !carriesSecrets(u) {
			return errors.New("identity roster account must be an HTTPS URL or loopback HTTP")
		}
	}
	if (c.CLIClientID == "") != (c.Audience == "") {
		return errors.New("identity roster requires cli_client_id and audience together")
	}
	return nil
}

// way is where a command line signs in to this hub: at the issuer, or for a
// key narrowed to some methods at the account app. Without a client of its own
// at the issuer it signs in nowhere.
func (v *Identity) way() terminal.Way {
	c := v.Roster
	if c == nil || c.CLIClientID == "" {
		return terminal.Way{}
	}
	w := terminal.Way{Issuer: v.OIDC.Issuer, ClientId: c.CLIClientID, Audience: c.Audience}
	if c.Account != "" {
		w.Account, w.App = c.Account, c.app()
	}
	return w
}

func (c Roster) app() string { return cmp.Or(c.App, "cxz") }

type directory struct {
	// Order a sign-in, a notification and a periodic refresh for the same
	// holder. The fixed set of locks does not grow with the directory.
	checks   [256]sync.Mutex
	conn     *grpc.ClientConn
	tenants  *tenancy.Tenancy
	accounts *standing.Accounts
	rights   *reach.Holders
	keys     *relay.Relay
	people   *person.People
	// callers reads the credentials of programs.
	callers auth.Handler
}

type keyOwner struct{}

// Holder IDs end in random bytes.
func (d *directory) lock(id uuid.UUID) func() {
	mu := &d.checks[id[15]]
	mu.Lock()
	return mu.Unlock
}

func openDirectory(c Roster, issuer string, client *http.Client) (*directory, error) {
	conn, err := tenancy.Dial(c.Address, tenancy.Dialing{Ca: c.CA, Insecure: c.Insecure})
	if err != nil {
		return nil, err
	}
	d := &directory{conn: conn}
	defer func() {
		if err != nil {
			conn.Close()
		}
	}()
	d.tenants, err = tenancy.New(tenancy.Config{Conn: conn, Key: c.Key, Tenant: c.Tenant})
	if err != nil {
		return nil, err
	}
	as := d.tenants.AsOne()
	d.accounts, err = standing.New(standing.Config{Conn: conn, As: as})
	if err != nil {
		return nil, err
	}
	d.rights, err = reach.New(reach.Config{Conn: conn, As: as})
	if err != nil {
		return nil, err
	}
	d.keys, err = relay.New(relay.Config{
		Conn: conn, As: as, App: c.app(), Account: terminal.Account{At: c.Account, Http: client},
		Who: func(ctx context.Context) (pdid.Id, pdid.Id, error) {
			id, ok := ctx.Value(keyOwner{}).(uuid.UUID)
			if !ok || id == uuid.Nil || id == hubstore.LocalOwner {
				return pdid.Nil, pdid.Nil, relay.ErrNobody
			}
			tenant, err := d.tenants.One(ctx)
			return pdid.Id(id), tenant.Id, err
		},
	})
	if err != nil {
		return nil, err
	}
	d.people, err = person.New(person.Config{Conn: conn, As: as})
	if err != nil {
		return nil, err
	}
	// Roster is asked about a key each time it is shown, so that one that was
	// revoked is refused at once.
	api := relying.ApiConfig{Conn: conn, As: as, Accounts: d.accounts, KeyCache: &relying.KeyCache{}}
	if c.CLIClientID != "" {
		api.Issuer, api.Audience, api.ClientIDs = issuer, c.Audience, []string{c.CLIClientID}
	}
	d.callers, err = relying.Api(oidc.ClientContext(context.Background(), client), api)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Use only tenant-wide grants. Site-specific permissions cannot implicitly
// authorize every machine attached to a hub.
func (m *members) permissions(ctx context.Context, id uuid.UUID, issued time.Time) (reach.Reach, error) {
	if id == hubstore.LocalOwner && m.config.TokenLogin {
		return reach.Reach{Everywhere: []string{"/*.*/*"}}, nil
	}
	d := m.directory
	if d == nil || id == hubstore.LocalOwner || id == uuid.Nil {
		return reach.Reach{}, errSuspended
	}
	if err := d.accounts.Held(ctx, pdid.Id(id), issued); err != nil {
		if errors.Is(err, standing.ErrRefused) {
			return reach.Reach{}, errSuspended
		}
		return reach.Reach{}, err
	}
	return d.admits(ctx, id)
}

// admits is what somebody in good standing may do here, or [errSuspended].
func (d *directory) admits(ctx context.Context, id uuid.UUID) (reach.Reach, error) {
	allowed, err := d.rights.Reach(ctx, pdid.Id(id))
	if errors.Is(err, reach.ErrNoPerson) || err == nil && !allowed.Covers(useMethod) {
		return reach.Reach{}, errSuspended
	}
	return allowed, err
}

func (d *directory) forget(id uuid.UUID) {
	d.accounts.Recheck(pdid.Id(id))
	d.rights.Recheck(pdid.Id(id))
}

// Subscribe before reconciling. A reconnect and the periodic check cover
// changes missed while the stream was down.
func (a *browserAuth) watchRoster(ctx context.Context) {
	d := a.members.directory
	for ctx.Err() == nil {
		as, err := d.tenants.AsOne()(ctx)
		if err == nil {
			var events rstr.SyncService_WatchClient
			events, err = rstr.NewSyncServiceClient(d.conn).Watch(as, &rstr.SyncWatchRequest{})
			if err == nil {
				if header, e := events.Header(); e == nil && header != nil {
					a.reconcile(ctx)
				}
				for {
					event, e := events.Recv()
					if e != nil {
						break
					}
					id, e := pdid.From(event.GetHolder())
					if e != nil {
						continue
					}
					// Do not accrue state for every person in the tenant.
					if _, e := a.members.store.User(ctx, uuid.UUID(id)); e == nil {
						a.refreshMember(ctx, uuid.UUID(id))
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

// The ticker covers missed events, including external key revocations.
// People without a node or a live session are checked on their next sign-in.
func (a *browserAuth) reconcile(ctx context.Context) {
	active := map[uuid.UUID]bool{}
	a.hub.mu.RLock()
	// A temporary outage also cancels credentials of people without
	// attached nodes. Include them until roster answers again.
	for id, why := range a.hub.suspended {
		if why == rosterUnavailable {
			active[id] = true
		}
	}
	for _, n := range a.hub.nodes {
		active[n.owner] = true
	}
	a.hub.mu.RUnlock()
	a.mu.Lock()
	for _, s := range a.sessions {
		active[s.user.ID] = true
	}
	a.mu.Unlock()
	uses := &a.members.uses
	uses.mu.Lock()
	for use := range uses.open {
		active[use.user] = true
	}
	uses.mu.Unlock()
	for id := range active {
		if ctx.Err() != nil {
			return
		}
		if id != hubstore.LocalOwner {
			a.refreshMember(ctx, id)
		}
	}
}

// Watch and the ticker may race. Serialize their reads for this holder,
// without holding the hub's node or session locks over a remote call.
func (a *browserAuth) refreshMember(ctx context.Context, id uuid.UUID) {
	d := a.members.directory
	unlock := d.lock(id)
	defer unlock()
	d.forget(id)
	rights, err := a.members.permissions(ctx, id, time.Now())
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		a.suspend(id, err)
		return
	}
	a.hub.mu.Lock()
	delete(a.hub.suspended, id)
	a.hub.mu.Unlock()

	a.mu.Lock()
	sessions := map[[32]byte]browserSession{}
	for key, s := range a.sessions {
		if s.user.ID == id {
			sessions[key] = s
		}
	}
	a.mu.Unlock()
	for key, s := range sessions {
		if !slices.Equal(s.grants.Everywhere, rights.Everywhere) || d.accounts.Held(ctx, pdid.Id(id), s.user.Issued) != nil {
			a.mu.Lock()
			if _, ok := a.sessions[key]; ok {
				a.revoke(key)
			}
			a.mu.Unlock()
		}
	}
	a.members.uses.revalidate(ctx, id)
}

func (a *browserAuth) suspend(id uuid.UUID, cause error) {
	why := rosterUnavailable
	if errors.Is(cause, errSuspended) {
		why = "no access to this hub"
	}
	a.hub.changing.Lock()
	a.hub.mu.Lock()
	if a.hub.suspended == nil {
		a.hub.suspended = make(map[uuid.UUID]string)
	}
	before := a.hub.suspended[id]
	a.hub.suspended[id] = why
	a.hub.mu.Unlock()
	nodes := a.hub.nodesOf(id)
	a.hub.changing.Unlock()
	a.endSessions(id)
	for _, node := range nodes {
		node.drop()
	}
	if before != why {
		log.Printf("cxz web: user %s is suspended with %d nodes: %s", id, len(nodes), why)
	}
}

func (a *browserAuth) startDirectory() func() {
	if a.members.directory == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { a.watchRoster(ctx) })
	wg.Go(func() {
		t := time.NewTicker(standing.HeldTtl)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.reconcile(ctx)
			}
		}
	})
	return func() { cancel(); wg.Wait(); a.members.directory.conn.Close() }
}
