// Package lifecycle is the application's payday server layer. Generated Sink
// owns resource storage; runtime owns process/volume effects and durable journals.
package lifecycle

import (
	"context"
	"database/sql"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/ent"
	"github.com/lesomnus/cxz/internal/ent/migrate"
	"github.com/lesomnus/cxz/internal/observe"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceid"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/bare"
	"github.com/lesomnus/cxz/server/pd"
	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/rename"
	"github.com/lesomnus/payday/valid"
	"github.com/lesomnus/payday/watch"
	"github.com/protobuf-orm/ent/dialect"
	entsql "github.com/protobuf-orm/ent/dialect/sql"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sync"
	"sync/atomic"
	"time"
)

type Runtime interface {
	api.SessionsServer
	assets.Uploader
	RegisterProject(context.Context, string, string) (*api.Project, error)
	// CheckContainer answers what StartContainer would refuse or ask if it had
	// to make a container, and does nothing.
	CheckContainer(context.Context, *api.ProjectRequest) error
	ResourceSnapshot(context.Context) (*api.ProjectList, *api.SessionList, error)
	// SetSessionTitle persists a manual title for a resolved runtime ID without
	// executing auxiliary AI or calling back into the resource layer.
	SetSessionTitle(context.Context, string, string) (string, error)
}
type shared struct {
	resources     *ent.Client
	db            *sql.DB
	transition    sync.RWMutex
	mu            sync.Mutex
	sessionStarts sync.Map
	// linkMu serializes the read-check-write a task link needs: two sessions
	// adding opposite blocking edges at once would otherwise both read a graph
	// without the other's edge and both pass the cycle check.
	linkMu         sync.Mutex
	projections    *projectionLock
	initialMu      sync.Mutex
	initialized    bool
	retainedMemory bool
	manager        bool
	observedMu     sync.Mutex
	observedAt     time.Time
	watchers       atomic.Int64
	watch          *watch.Watch
	runtime        Runtime
	observe        *observe.Log
	notifications  *notificationState
	// skills tells this layer's skill watchers what changed (skills.go).
	skills skillHub
}

// Reconcile is a low-frequency safety net for changes made outside cxz.
func (s Layer) Reconcile(ctx context.Context) error {
	return s.sync(ctx)
}

type Layer struct {
	resource.Overlay
	shared *shared
	bound  bool
}
type builder struct{ shared *shared }

func (b builder) Build(next resource.Server) (resource.Server, error) {
	return Layer{Overlay: resource.NewOverlay(next), shared: b.shared}, nil
}

// A separate database keeps the runtime registry/journal untouched. It also
// owns sessions registered before their first runtime manifest exists.
type Options struct {
	Notifications bool
	// RetainedMemory seeds missing identities without overwriting live runtime status.
	RetainedMemory bool
	// Manager marks the installation-wide role. The same handlers also run in
	// a project runtime, against a replica of these rows that only the Manager
	// writes, so anything that has to be decided from the authoritative copy
	// has to know which of the two it is answering as.
	Manager bool
}

func migrateSchema(ctx context.Context, db *sql.DB, driver dialect.Driver) error {
	if err := migrateSessionSchema(ctx, db); err != nil {
		return err
	}
	if err := migrateProjectSchema(ctx, db); err != nil {
		return err
	}
	// payday renamed a receipt's `data_read` to `date_read` and no longer
	// moves it itself (it keeps nothing for an earlier payday until its first
	// app launches), so a store made before that is moved here, before the
	// migration adds the new column empty beside the old one.
	if err := rename.Columns(ctx, db, dialect.SQLite, []rename.Column{{Table: "notificationreceiptrecord", From: "data_read", To: "date_read"}}); err != nil {
		return err
	}
	if err := migrate.NewSchema(driver).Create(ctx); err != nil {
		return err
	}
	if err := memoryVersionSchema(ctx, db); err != nil {
		return err
	}
	return accountIdentitySchema(ctx, db)
}

func Build(ctx context.Context, db *sql.DB, r Runtime, o *observe.Log, options ...Options) (resource.Server, error) {
	driver := entsql.OpenDB(dialect.SQLite, db)
	client := ent.NewClient(ent.Driver(driver))
	// Every step that shapes the store goes inside, so one that a newer payday
	// or another app wrote is refused before anything in it is changed.
	if err := valid.Migrate(ctx, db, dialect.SQLite, pd.App, func(ctx context.Context) error {
		return migrateSchema(ctx, db, driver)
	}); err != nil {
		return nil, err
	}
	broker, err := (config.WatchConfig{Broker: config.BrokerMemory}).Build(ctx, config.DbConfig{Driver: "sqlite3"})
	if err != nil {
		return nil, err
	}
	w := watch.New(broker)
	sink, err := pd.NewSink(client, bare.WithMinter(pd.Minter()), bare.WithScope(pd.Wall()), bare.WithRecorder(bare.Recorders{memoryVersionRecorder{}, managementAudit{pd.Recorder(audit.Contents{})}, taskWatchRecorder{Recorder: pd.WatchRecorder(w), watch: w}}))
	if err != nil {
		return nil, err
	}
	// Publish each committed Sink call, including background projection writes.
	shared := &shared{runtime: r, db: db, resources: client, watch: w, observe: o, projections: newProjectionLock()}
	if len(options) > 0 {
		shared.retainedMemory = options[0].RetainedMemory
		shared.manager = options[0].Manager
	}
	stack, err := resource.Build(sessionNamingSink{sink.WithWatch(w)}, pd.InterceptBuild([]grpc.UnaryServerInterceptor{projectReferencesUnary, taskWatchUnary(w)}, []grpc.StreamServerInterceptor{projectReferencesStream}), builder{shared}, pd.AuditBuild(), pd.GateBuild())
	if err != nil {
		return nil, err
	}
	if len(options) > 0 && options[0].Notifications {
		layer, _ := resource.Find[Layer](stack)
		shared.notifications, err = newNotifications(ctx, layer, stack, driver, w)
		if err != nil {
			return nil, err
		}
	}
	return stack, nil
}
func (s Layer) WithDriver(d dialect.Driver) (resource.Server, error) {
	next, err := enttx.Rebind(s.Next(), d)
	if err != nil {
		return nil, err
	}
	return Layer{Overlay: resource.NewOverlay(next), shared: s.shared, bound: true}, nil
}

var _ enttx.Binder[resource.Server] = Layer{}

func (s Layer) effect() error {
	if s.bound {
		return status.Error(codes.FailedPrecondition, "runtime effects cannot run inside a database transaction")
	}
	return nil
}
func (s Layer) Project() resource.ProjectServiceServer { return ProjectServer{s, s.Next().Project()} }
func (s Layer) Session() resource.SessionServiceServer { return SessionServer{s, s.Next().Session()} }

// Authentication/batch administration is intentionally not exposed through the
// local operator API. No dummy tenant or fabricated user is provisioned.
func (s Layer) Tenant() resource.TenantServiceServer {
	return resource.UnimplementedTenantServiceServer{}
}
func (s Layer) Holder() resource.HolderServiceServer {
	return resource.UnimplementedHolderServiceServer{}
}
func (s Layer) Outbox() resource.OutboxServiceServer {
	return resource.UnimplementedOutboxServiceServer{}
}
func (s Layer) Audit() resource.AuditServiceServer { return resource.UnimplementedAuditServiceServer{} }

// A connection is a fact about the client, not about this server: a manager does
// not know what name it was dialled by, or what else the client could dial. The
// contract is shared so that each client answers it from where it keeps that --
// the TUI from settings.jsonc, a browser from its own origin -- and the manager
// answers that it is not the one to ask. Left to the store it would serve an
// empty table instead, which is a worse answer than a refusal.
// See docs/plans/web-connections.md.
func (s Layer) Connection() resource.ConnectionServiceServer {
	return resource.UnimplementedConnectionServiceServer{}
}

func ptr[T any](v T) *T { return &v }
func resourceID(domain byte, runtimeID string) []byte {
	return resourceid.Bytes(domain, runtimeID)
}
func projectRef(id string) *resource.ProjectRef {
	return projectid.Ref(id)
}
func sessionRef(id string) *resource.SessionRef {
	return resource.SessionRef_builder{RuntimeId: &id}.Build()
}
func closed() error {
	return status.Error(codes.PermissionDenied, "general resource writes are closed; use explicit lifecycle RPCs")
}
