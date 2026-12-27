package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/auxiliary"
	"github.com/lesomnus/cxz/internal/containerterm"
	"github.com/lesomnus/cxz/internal/convindex"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/installationid"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/publicfetch"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/cxz/internal/telemetryauth"
	"github.com/lesomnus/cxz/internal/telemetrystore"
	"github.com/lesomnus/cxz/internal/transport"
	"google.golang.org/grpc"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type Project struct {
	// StorageID preserves pre-UUID paths and immutable Docker ownership labels.
	StorageID                                                                                            string `json:",omitempty"`
	ID, Workspace, Name, Config, ContainerID, Network, Volume, Token, RemoteWorkspace, RemoteUser, Error string
	// TrustedConfig is what a person said yes to, see trust.consent, and ConfigDigest is what the last provision rendered. A boolean
	// used to stand in for the first of these and never expired. See cxz#274.
	TrustedConfig, ConfigDigest string
	// TrustedImage is the same for what the image adds, see consentTo.
	TrustedImage string `json:",omitempty"`
	Sessions     []*api.Session
	Job          ProvisionJob
	// Kube is the project's own settings when it runs as a Kubernetes pod.
	Kube *KubeProject `json:",omitempty"`
	// Asleep is set while cxz keeps the project's pod down for being idle.
	Asleep *KubeSleep `json:",omitempty"`
}
type Runtime struct{ ProjectID, LegacyProjectID, Workspace, Token, Claude, Codex string }
type Manager struct {
	operations operations // see operation.go
	follows    follows    // see follow_sessions.go
	// Set once the telemetry store is reachable, possibly after startup; read
	// through telemetryClient from request handlers.
	telemetry       atomic.Pointer[telemetrystore.Client]
	telemetryAux    map[string]map[string]telemetryauth.Session // protected by writeMu
	removedSessions map[string]bool                             // protected by writeMu; rejects late frames after removal
	auxStop         context.CancelFunc
	auxDone         chan struct{}
	auxMu           sync.Mutex
	aux             *auxiliary.Controller
	paths           containerterm.WispPool
	dockerMu        sync.Mutex
	filesMu         sync.Mutex
	skillsMu        sync.Mutex
	skillFetcher    publicfetch.Fetcher
	skillStage      *skillsource.Stage
	modelsMu        sync.Mutex
	opsMu           sync.Mutex
	writeMu         sync.Mutex
	ops             map[string]*sync.Mutex
	mu              sync.Mutex // serializes session sweeps
	// slowSince is when each project's runtime could first not be asked for its
	// sessions, without being known to be absent; runtimeGone is the projects
	// whose runtime is absent or outlasted the grace. Protected by mu. See
	// noteSweep.
	slowSince   map[string]time.Time
	runtimeGone map[string]bool
	// sweepClient replaces client in tests of the sweep.
	sweepClient func(context.Context, *Project) (*grpc.ClientConn, api.SessionsClient, error)
	// outdated is the projects whose runtime was another build when they were
	// last asked, at runtimesAt.
	runtimesMu sync.Mutex
	runtimesAt time.Time
	outdated   []cxzupdate.OutdatedRuntime
	// hubMu orders changes of what the hub asked for, and is taken after
	// rollout.lock by whoever takes both. See hub_updates.go.
	hubMu    sync.Mutex
	hubAsked []time.Time
	hubWake  chan struct{}
	// kube is set when projects run as pods; nothing then asks Docker for a
	// project. See kube_backend.go.
	kube         *kube.Client
	kubeSettings KubeSettings
	// idleSince is when each project was first seen idle, without having been
	// busy since. Only the idle loop uses it.
	idleSince map[string]time.Time
	// Woken, when set, is told that sessions run again that nobody resumed
	// through this server's API, which is how it learns their state otherwise.
	Woken func()
	DB    *sql.DB
	// Conversations is the installation's searchable record of what was said.
	// The manager is where every project's events are consolidated, so it is
	// where they are extracted; a nil index simply means nothing is indexed.
	Conversations                                             *convindex.Index
	Root, Owner, WorkspaceRoot, ToolsVolume, Image, Container string
	// StateVolume is the manager's own state volume. A project's state is a
	// subdirectory of it rather than a volume of its own, which is what lets the
	// manager read a session's conversation instead of keeping a copy of it.
	// Empty on an installation that predates that, where projects still carry
	// their own volume.
	StateVolume string
}

// newProjectVolume is empty when this manager keeps project state in its own
// volume, which is the arrangement that lets it read a session's conversation.
// It is a volume name only on an installation that predates that.
func (m *Manager) newProjectVolume(id string) string {
	if m.StateVolume != "" {
		return ""
	}
	return "cxz-" + m.Owner[:12] + "-" + id + "-state"
}

// projectState is where a project's state lives under the manager's root, and
// the subpath of the manager's volume that the project container sees as
// /cxz/state. One directory, named by the project, mounted into one container.
func (m *Manager) projectState(id string) (dir, subpath string) {
	return filepath.Join(m.Root, "projects", id, "state"), path.Join("projects", id, "state")
}

// ConversationSessions lists every session the installation knows of, newest
// conversation first, from what the manager has already cached: asking each
// project would mean opening it, which is what the index exists to avoid.
func (m *Manager) ConversationSessions(ctx context.Context) []core.Session {
	m.mu.Lock()
	all, err := m.all(ctx)
	m.mu.Unlock()
	if err != nil {
		return nil
	}
	var out []core.Session
	for _, p := range all {
		for _, s := range p.Sessions {
			out = append(out, core.Session{ID: s.Id, ProjectID: p.ID, Title: s.Title, Kind: s.Agent, CreatedAt: s.CreatedAt})
		}
	}
	return out
}

func (m *Manager) projectLock(id string) *sync.Mutex {
	m.opsMu.Lock()
	defer m.opsMu.Unlock()
	if m.ops == nil {
		m.ops = map[string]*sync.Mutex{}
	}
	if m.ops[id] == nil {
		m.ops[id] = &sync.Mutex{}
	}
	return m.ops[id]
}

func New(db *sql.DB, root string) (*Manager, error) {
	m := &Manager{hubWake: make(chan struct{}, 1), DB: db, Root: root, Owner: os.Getenv("CXZ_OWNER"), WorkspaceRoot: os.Getenv("CXZ_WORKSPACE_ROOT"), ToolsVolume: os.Getenv("CXZ_TOOLS_VOLUME"), StateVolume: os.Getenv("CXZ_STATE_VOLUME"), Image: os.Getenv("CXZ_MANAGER_IMAGE"), Container: os.Getenv("CXZ_MANAGER_CONTAINER")}
	if e := m.useKubernetes(); e != nil {
		return nil, e
	}
	_, e := db.Exec(`CREATE TABLE IF NOT EXISTS projects(id TEXT PRIMARY KEY,data BLOB NOT NULL)`)
	if e != nil {
		return nil, e
	}
	// Nothing here depends on it, so a manager without one still runs.
	if err := installationid.Ensure(root); err != nil {
		fmt.Fprintln(os.Stderr, "installation id:", err)
	}
	if e = m.migrateProjectIdentities(context.Background()); e != nil {
		return nil, e
	}
	// Skills registered when the library was the share directory are brought
	// into the manager's own, once; delivery reads only that.
	if failed, err := skillconfig.MigrateLegacy(root); err != nil || len(failed) > 0 {
		fmt.Fprintf(os.Stderr, "skills: could not bring into the library %v: %v\n", failed, err)
	}
	if m.skillStage, e = skillsource.NewStage(filepath.Join(root, "skill-uploads")); e != nil {
		return nil, e
	}
	manifests, e := filepath.Glob(filepath.Join(root, "projects", "*", "project.json"))
	if e != nil {
		return nil, e
	}
	for _, file := range manifests {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var p Project
		if err = json.Unmarshal(b, &p); err != nil {
			return nil, fmt.Errorf("invalid project manifest %s: %w", file, err)
		}
		if p.storageID() != filepath.Base(filepath.Dir(file)) {
			return nil, fmt.Errorf("project manifest identity mismatch")
		}
		// Recreate only empty host-tmpfs directories after an engine-host reboot.
		// Older installations without the host mount remain readable until upgrade.
		if _, err := os.Stat("/cxz/host-secrets"); err == nil {
			if _, err = m.prepareSecretRoot(&p); err != nil {
				return nil, err
			}
		}
		if p.Job.State == "running" {
			p.Job.State = "interrupted"
			p.Error = "manager stopped during " + p.Job.Step + "; retry cxz project up (prompts are never resent)"
			if err = core.WriteJSON(file, &p); err != nil {
				return nil, err
			}
			b, err = json.Marshal(&p)
			if err != nil {
				return nil, err
			}
		}
		if _, err = db.Exec("INSERT INTO projects VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", p.ID, b); err != nil {
			return nil, err
		}
		// A replacement manager has a new Docker network namespace. Reconnect
		// its project networks without touching any project container/process.
		if m.Container != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if _, err := dockerx.Run(ctx, "network", "inspect", p.Network); err == nil {
				if err = m.ensureProjectNetwork(ctx, &p); err != nil {
					cancel()
					return nil, err
				}
				if _, err = dockerx.Run(ctx, "network", "connect", p.Network, m.Container); err != nil {
					v, ie := dockerx.Inspect(ctx, m.Container)
					if ie != nil || v.NetworkSettings.Networks[p.Network].IPAddress == "" {
						cancel()
						return nil, err
					}
				}
			}
			cancel()
		}
	}
	if m.Container != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := m.Projects(ctx); err != nil {
			return nil, fmt.Errorf("startup inventory: %w", err)
		}
	}
	return m, e
}
func (m *Manager) save(ctx context.Context, p *Project) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Join(m.Root, "projects", p.storageID()), 0700); e != nil {
		return e
	}
	if e = core.WriteJSON(filepath.Join(m.Root, "projects", p.storageID(), "project.json"), p); e != nil {
		return e
	}
	if err := m.writeTelemetryRegistry(p); err != nil {
		fmt.Fprintln(os.Stderr, "telemetry registry:", err)
	}
	if _, e = m.DB.ExecContext(ctx, "INSERT INTO projects VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", p.ID, b); e == nil {
		m.follows.project(p.ID)
	}
	return e
}
func (m *Manager) all(ctx context.Context) ([]*Project, error) {
	rows, e := m.DB.QueryContext(ctx, "SELECT data FROM projects ORDER BY rowid DESC")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []*Project
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var p Project
		if e = json.Unmarshal(b, &p); e != nil {
			return nil, e
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}
func (m *Manager) resolve(ctx context.Context, path string) (*Project, error) {
	all, e := m.all(ctx)
	if e != nil {
		return nil, e
	}
	for _, p := range all {
		if p.ID == path || p.StorageID == path && path != "" || p.Workspace == path {
			return p, nil
		}
	}
	var found *Project
	for _, p := range all {
		if p.Name == path {
			if found != nil {
				return nil, fmt.Errorf("ambiguous project name: use its id or path")
			}
			found = p
		}
	}
	if found != nil {
		return found, nil
	}
	return nil, fmt.Errorf("project not found: %s", path)
}

// client reaches a project's runtime. A failure is a runtimeAbsentError when
// the runtime was observed not to exist, rather than merely not reached.
func (m *Manager) client(ctx context.Context, p *Project, opts ...grpc.DialOption) (*grpc.ClientConn, api.SessionsClient, error) {
	if p.ContainerID == "" {
		return nil, nil, &runtimeAbsentError{&Precondition{Message: "project has no container"}}
	}
	if m.kube != nil {
		addr, e := m.kubeAddress(ctx, p)
		if e != nil {
			return nil, nil, e
		}
		conn, e := transport.Remote(addr, p.Token, opts...)
		if e != nil {
			return nil, nil, e
		}
		return conn, resourceclient.New(conn), nil
	}
	v, e := dockerx.Owned(ctx, p.ContainerID, m.Owner, p.storageID())
	if dockerx.Missing(e) {
		return nil, nil, &runtimeAbsentError{e}
	}
	if e != nil {
		return nil, nil, e
	}
	if !v.State.Running {
		return nil, nil, &runtimeAbsentError{fmt.Errorf("project is stopped; run cxz project up")}
	}
	ip := v.NetworkSettings.Networks[p.Network].IPAddress
	if ip == "" {
		return nil, nil, fmt.Errorf("project network is not attached")
	}
	conn, e := transport.Remote(ip+":7348", p.Token, opts...)
	if e != nil {
		return nil, nil, e
	}
	return conn, resourceclient.New(conn), nil
}
func (m *Manager) ClientFor(ctx context.Context, id string) (*grpc.ClientConn, api.SessionsClient, error) {
	all, e := m.all(ctx)
	if e != nil {
		return nil, nil, e
	}
	for _, p := range all {
		for _, s := range p.Sessions {
			if s.Id == id {
				return m.client(ctx, p)
			}
		}
	}
	return nil, nil, fmt.Errorf("session not found: %s", id)
}

// ClientForProject uses the same ownership, running-state and private token
// checks as session forwarding, including projects with no sessions yet.
func (m *Manager) ClientForProject(ctx context.Context, id string) (*grpc.ClientConn, error) {
	p, err := m.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	conn, _, err := m.client(ctx, p)
	return conn, err
}
func (m *Manager) Get(ctx context.Context, id string) (*api.Session, error) {
	list, e := m.Sessions(ctx)
	if e != nil {
		return nil, e
	}
	for _, s := range list.Sessions {
		if s.Id == id {
			return s, nil
		}
	}
	return nil, fmt.Errorf("session not found: %s", id)
}
func (m *Manager) Projects(ctx context.Context) (*api.ProjectList, error) {
	all, e := m.all(ctx)
	if e != nil {
		return nil, e
	}
	if m.kube != nil {
		return m.kubeProjects(ctx, all)
	}
	// One look at Docker answers for every project, and whether it answered at
	// all decides what can be said. A list of registered projects is still a
	// list when Docker cannot be reached: what is unknown is the containers.
	inventory, lookErr := dockerx.List(ctx, "label=cxz.owner="+m.Owner)
	out := &api.ProjectList{}
	seen := map[string]bool{}
	for _, p := range all {
		if lookErr == nil {
			lock := m.projectLock(p.ID)
			if lock.TryLock() {
				latest, err := m.resolve(ctx, p.ID)
				if err == nil {
					p = latest
					err = m.reconcile(ctx, p, inventory)
				}
				lock.Unlock()
				if err != nil {
					return nil, err
				}
			}
		}
		seen[p.ContainerID] = true
		out.Projects = append(out.Projects, &api.Project{Id: p.ID, Workspace: p.Workspace, Name: p.Name, Config: p.Config, ContainerId: p.ContainerID, ContainerName: containerName(p, inventory, lookErr), State: containerState(p, inventory, lookErr), Error: p.Error, RemoteUser: p.RemoteUser, RemoteWorkspace: p.RemoteWorkspace, ProvisionState: p.Job.State, ProvisionStep: p.Job.Step, ProvisionAttempt: p.Job.Attempt, RuntimeOutdated: m.runtimeOutdated(p.ID)})
	}
	if lookErr != nil {
		return out, nil
	}
	foreign, e := dockerx.List(ctx, "label=devcontainer.local_folder")
	if e != nil {
		return nil, e
	}
	for _, v := range foreign {
		if !seen[v.ID] && v.Config.Labels["cxz.ignore"] != "true" {
			out.Projects = append(out.Projects, &api.Project{Workspace: v.Config.Labels["devcontainer.local_folder"], ContainerId: v.ID, Name: strings.TrimPrefix(v.Name, "/"), State: "foreign"})
		}
	}
	return out, nil
}

// StartContainer makes the project run. Once accepted the start is the
// manager's: ctx leaving ends the wait for it and not the start itself.
func (m *Manager) StartContainer(ctx context.Context, r *api.ProjectRequest) (*api.Receipt, error) {
	if err := settings.ValidateModel(r.Model); err != nil {
		return nil, err
	}
	if r.Agent != "" && r.Agent != "claude" && r.Agent != "codex" {
		return nil, fmt.Errorf("agent must be claude or codex")
	}
	if m.kube != nil {
		return m.kubeStart(ctx, r)
	}
	path := r.Workspace
	if path == "" {
		return nil, fmt.Errorf("workspace required")
	}
	existing, e := m.resolve(ctx, path)
	if e == nil {
		path = existing.Workspace
	} else {
		path, e = m.workspaceDirectory(path)
		if e != nil {
			return nil, e
		}
		existing, _ = m.resolve(ctx, path)
	}
	p := existing
	if p == nil {
		registered, err := m.Register(ctx, path, r.Config)
		if err != nil {
			return nil, err
		}
		p, err = m.resolve(ctx, registered.Id)
		if err != nil {
			return nil, err
		}
	}
	containers, err := m.owned(ctx, p)
	if err != nil {
		return nil, err
	}
	_, answer, err := m.ask(ctx, p, r, len(containers) == 0)
	if err != nil {
		return nil, err
	}
	return m.operate(ctx, r, p.ID, startKind(r, answer), nil, func(ctx context.Context, p *Project) (*api.Receipt, error) {
		return m.start(ctx, p, r, answer)
	})
}

// ask puts the question a start raises to its caller, before the start is one:
// a caller who has not said yes neither starts anything nor waits with someone
// who has. What it reads may change before the start's turn comes, so the
// answer is good only for what was read here, and the start decides again.
// makes says that the start is to make a container, and not to start one.
func (m *Manager) ask(ctx context.Context, p *Project, r *api.ProjectRequest, makes bool) (*trust, answer, error) {
	asked := *p
	if r.Config != "" {
		asked.Config = r.Config
	}
	// Not the project's own directory: a start may be running from it.
	dir := filepath.Join(m.Root, "projects")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, answer{}, err
	}
	dir, err := os.MkdirTemp(dir, askPrefix)
	if err != nil {
		return nil, answer{}, err
	}
	defer os.RemoveAll(dir)
	rendered, err := m.render(ctx, &asked, dir)
	if err != nil {
		return nil, answer{}, err
	}
	if makes {
		if err = m.readImages(ctx, p, rendered.trust); err != nil {
			return nil, answer{}, err
		}
	}
	said, err := rendered.trust.answer(p, r.TrustConfig)
	return rendered.trust, said, err
}

// CheckContainer refuses and asks what StartContainer would if the project had
// no container, and leaves the project and the container it has alone. Nothing
// is claimed for it, so a start may be running.
func (m *Manager) CheckContainer(ctx context.Context, r *api.ProjectRequest) error {
	p, err := m.resolve(ctx, r.Workspace)
	if err != nil {
		return err
	}
	if m.kube != nil {
		_, err = kubeAsk(p, r)
		return err
	}
	asked := *p
	t, _, err := m.ask(ctx, &asked, r, true)
	if err != nil {
		return err
	}
	// An image that is not here is only what its registry says it is, or
	// nothing at all. The person has said what they are going to say by now.
	return m.settleImages(ctx, &asked, t)
}

// startKind tells starts apart by what was read for them and by whether it was
// said yes to, so that joining one never answers for something else.
func startKind(r *api.ProjectRequest, answer answer) operationKind {
	return operationKind{name: "start", key: fmt.Sprintf("%q %q %t %s %s", r.Config, r.Agent, r.TrustConfig, answer.about, answer.image), limit: provisionLimit, provisions: true}
}

// start is StartContainer's work, under the project's lock.
func (m *Manager) start(ctx context.Context, p *Project, r *api.ProjectRequest, answer answer) (result *api.Receipt, retErr error) {
	defer m.runtimeReplaced(p.ID)
	if r.Config != "" {
		p.Config = r.Config
	}
	// A container that is there is started, not made again. The Dev Container
	// CLI runs the start-time hooks and leaves the create-time ones done, so
	// returning takes seconds; making one is the long way round -- image,
	// create-time hooks, tools -- and is what happens when there is nothing to
	// start. One verb either way: what a person asked for is that the project
	// runs. See docs/plans/project-lifecycle-api.md.
	containers, e := m.owned(ctx, p)
	if e != nil {
		return nil, e
	}
	if len(containers) > 0 {
		if e = m.startContainer(ctx, p, r.Agent, answer); e != nil {
			return nil, e
		}
		return &api.Receipt{ClientId: r.ClientId, Status: "started"}, nil
	}
	rendered, e := m.render(ctx, p, m.projectDir(p))
	if e != nil {
		return nil, e
	}
	if e = m.readImages(ctx, p, rendered.trust); e != nil {
		return nil, e
	}
	// Everything that will be acted on has been rendered, so this is where the
	// one question gets asked -- before an image is built or a container made.
	if e = rendered.trust.decide(p, answer); e != nil {
		return nil, e
	}
	p.Job.Attempt++
	if e = m.checkpoint(ctx, p, "inventory"); e != nil {
		return nil, e
	}
	defer m.recordFailure(ctx, p, &retErr)
	foreign, e := dockerx.List(ctx, "label=devcontainer.local_folder="+p.Workspace)
	if e != nil {
		return nil, e
	}
	for _, v := range foreign {
		if v.Config.Labels["cxz.owner"] == m.Owner && v.Config.Labels["cxz.project"] == p.storageID() {
			if p.ContainerID != "" && p.ContainerID != v.ID {
				if _, err := dockerx.Owned(ctx, p.ContainerID, m.Owner, p.storageID()); err == nil {
					return nil, fmt.Errorf("multiple owned workspace containers; inspect cxz project ls before retrying")
				}
			}
			p.ContainerID = v.ID
			continue
		}
		// A container for this workspace that cxz does not own is not cxz's to
		// adopt or to delete. A confirmed recreate used to remove it; nothing
		// does now. See docs/plans/project-lifecycle-api.md.
		return nil, fmt.Errorf("foreign container %s holds this workspace; remove it yourself or point this project at another workspace", v.ID[:12])
	}
	if stateMovable(p) {
		if e = m.migrateProjectState(ctx, p); e != nil {
			return nil, e
		}
		// A container made again is made on the network the manager has now,
		// not the one its last container was on.
		p.Network = m.sharedNetwork()
	}
	// The Dev Container CLI reuses an existing container and ignores a changed
	// configuration without a word, so noticing is cxz's job. An empty digest
	// is a project provisioned before this was recorded: adopt what it renders
	// now rather than calling the unknown a change.
	if p.ContainerID != "" && p.ConfigDigest != "" && p.ConfigDigest != rendered.trust.Digest() {
		return nil, fmt.Errorf("configuration changed; run cxz project recreate to apply it to the existing container")
	}
	if len(rendered.trust.missing) > 0 {
		if e = m.checkpoint(ctx, p, "image"); e != nil {
			return nil, e
		}
	}
	if e = m.settleImages(ctx, p, rendered.trust); e != nil {
		return nil, e
	}
	p.ConfigDigest = rendered.trust.Digest()
	if e = m.save(ctx, p); e != nil {
		return nil, e
	}
	kind := r.Agent
	if kind == "" && len(p.Sessions) > 0 {
		kind = p.Sessions[0].Agent
	}
	if kind == "" {
		kind = "claude"
	}
	if e = m.provision(ctx, p, kind, rendered); e != nil {
		return nil, e
	}
	p.Error = ""
	if e = m.save(ctx, p); e != nil {
		return nil, e
	}
	conn, client, e := m.client(ctx, p)
	if e != nil {
		return nil, e
	}
	defer conn.Close()
	if e = m.checkpoint(ctx, p, "runtime-ready"); e != nil {
		return nil, e
	}
	// Asking for the session list is how readiness is observed: the runtime
	// answers it only once it is serving. The answer itself is not wanted here.
	for i := 0; i < 150; i++ {
		q, cancel := context.WithTimeout(ctx, time.Second)
		_, e = client.List(q, &api.Empty{})
		cancel()
		if e == nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if e != nil {
		return nil, fmt.Errorf("project runtime not ready: %w", e)
	}
	if e = m.syncRuntimePreferences(ctx, client, p.ID); e != nil {
		return nil, e
	}
	// The container is up and its runtime answers. Sessions are not this
	// operation's business: the client decides whether to resume an agent, and
	// asks Session.Resume when it does. What the session half of this function
	// used to do lives in `resourceclient.Client.Open`, which every caller
	// already went through -- it has asked for `PrepareOnly` since the resource
	// API took over project lifecycle, so the code below it was unreachable.
	p.Job.State, p.Job.Step = "complete", "ready"
	p.Job.UpdatedAt = time.Now().UnixMilli()
	if e = m.save(ctx, p); e != nil {
		return nil, e
	}
	return &api.Receipt{ClientId: r.ClientId, Status: "created"}, nil
}
func (m *Manager) RemoveContainer(ctx context.Context, r *api.ProjectRequest) (*api.Receipt, error) {
	return m.containerOp(ctx, r, "remove", (*Manager).removeContainer, "removed; project, sessions, history and volumes retained")
}

// A session is stopped within stopBudget and the project as a whole within
// stopTotal. One budget used to cover every session of the project at once,
// which a project with many sessions does not fit; a recreate that only had to
// replace a container then failed with DeadlineExceeded after 30 seconds.
// See cxz#209.
var (
	stopBudget = 30 * time.Second
	stopTotal  = 2 * time.Minute
)

// stopSessions stops every live session of the project and refreshes what the
// manager knows about them. One session that cannot answer costs its own
// budget and is reported; it does not consume another session's.
//
// It used to page every session's whole history into the manager's database
// first, so that history would survive the container. The conversation is a
// file in the manager's volume now, so there is nothing to carry out: a
// recreate of a project with long conversations stopped paging gigabytes it
// already had. See cxz#268.
func (m *Manager) stopSessions(ctx context.Context, p *Project, client api.SessionsClient) error {
	ctx, cancel := context.WithTimeout(ctx, stopTotal)
	defer cancel()
	list, err := m.sessions(ctx, client)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range list.Sessions {
		if err := m.stopSession(ctx, client, s); err != nil {
			errs = append(errs, fmt.Errorf("session %s: %w", s.Id, err))
		}
	}
	if list, err = m.sessions(ctx, client); err == nil {
		p.Sessions = list.Sessions
		for _, s := range p.Sessions {
			s.ProjectId = p.ID
		}
	}
	return errors.Join(errs...)
}
func (m *Manager) sessions(ctx context.Context, client api.SessionsClient) (*api.SessionList, error) {
	q, cancel := context.WithTimeout(ctx, stopBudget)
	defer cancel()
	return client.List(q, &api.Empty{})
}
func (m *Manager) stopSession(ctx context.Context, client api.SessionsClient, s *api.Session) error {
	switch s.State {
	case "idle", "working", "waiting_input", "starting":
		q, cancel := context.WithTimeout(ctx, stopBudget)
		defer cancel()
		_, err := client.Stop(q, &api.Control{SessionId: s.Id, RunId: s.RunId, ClientId: core.ID()})
		return err
	}
	return nil
}

// Discover is where a workspace has devcontainer configurations. One that
// cannot be followed is among them: it is there, and taking the default instead
// would run something other than what the project says.
func Discover(path string) []string {
	var out []string
	dir := filepath.Join(path, ".devcontainer")
	for _, p := range []string{filepath.Join(dir, "devcontainer.json"), filepath.Join(path, ".devcontainer.json")} {
		if st, e := os.Stat(p); e == nil && !st.IsDir() || e != nil && (!errors.Is(e, fs.ErrNotExist) && !errors.Is(e, syscall.ENOTDIR) || broken(path, p)) {
			out = append(out, p)
		}
	}
	if broken(path, dir) {
		return out
	}
	extra, _ := filepath.Glob(filepath.Join(dir, "*", "devcontainer.json"))
	sort.Strings(extra)
	if out = append(out, extra...); len(out) > 0 {
		return out
	}
	// Such a link need not be to a configuration. With no other one it may be.
	links, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, p := range links {
		if broken(path, p) {
			return []string{filepath.Join(p, "devcontainer.json")}
		}
	}
	return nil
}

// broken reports a path that goes through a symbolic link below root and ends
// where nothing is, or nothing that the Manager can see.
func broken(root, name string) bool {
	if _, err := os.Stat(name); err == nil {
		return false
	}
	for ; within(root, name) && name != root; name = filepath.Dir(name) {
		if st, err := os.Lstat(name); err == nil {
			return st.Mode()&fs.ModeSymlink != 0
		}
	}
	return false
}
