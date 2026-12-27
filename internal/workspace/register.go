package workspace

import (
	"context"
	"errors"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// workspaceDirectory is the real path of a directory the Manager can mount. Its
// refusals reach whoever typed the path, who has no other way to learn the root.
func (m *Manager) workspaceDirectory(path string) (string, error) {
	refuse := func(code codes.Code, why string) (string, error) {
		return "", status.Errorf(code, "workspace %q %s; choose a directory under the workspace root %s", path, why, m.WorkspaceRoot)
	}
	if !filepath.IsAbs(path) {
		return refuse(codes.InvalidArgument, "is not an absolute path")
	}
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return refuse(codes.NotFound, "does not exist on the Manager's host, or is outside what it can see")
	}
	if err != nil {
		return refuse(codes.InvalidArgument, "cannot be read")
	}
	rel, err := filepath.Rel(m.WorkspaceRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return refuse(codes.InvalidArgument, "is outside what this installation may use")
	}
	st, err := os.Stat(real)
	if err != nil {
		return refuse(codes.InvalidArgument, "cannot be read")
	}
	if !st.IsDir() {
		return refuse(codes.InvalidArgument, "is not a directory")
	}
	return real, nil
}

// Register records workspace intent only. Docker operations belong to Up.
func (m *Manager) Register(ctx context.Context, path, config string) (*api.Project, error) {
	p, err := m.register(ctx, path, config)
	if err != nil {
		return nil, err
	}
	return m.observedView(ctx, p), nil
}

// observedView is projectView with what its container is doing. Whoever just
// registered a project offers to start it only when that is known.
func (m *Manager) observedView(ctx context.Context, p *Project) *api.Project {
	if m.kube != nil {
		if list, err := m.kubeProjects(ctx, []*Project{p}); err == nil && len(list.Projects) == 1 {
			return list.Projects[0]
		}
		return projectView(p)
	}
	inventory, err := dockerx.List(ctx, "label=cxz.owner="+m.Owner)
	v := projectView(p)
	v.State, v.ContainerName = containerState(p, inventory, err), containerName(p, inventory, err)
	return v
}

func (m *Manager) register(ctx context.Context, path, config string) (*Project, error) {
	if m.kube != nil {
		return m.kubeRegister(ctx, path, config)
	}
	if p, err := m.resolve(ctx, path); err == nil {
		return p, nil
	}
	path, err := m.workspaceDirectory(path)
	if err != nil {
		return nil, err
	}
	if err = addable(&Project{Workspace: path, Config: config}); err != nil {
		return nil, err
	}
	lock := m.projectLock(path)
	lock.Lock()
	defer lock.Unlock()
	if p, err := m.resolve(ctx, path); err == nil {
		return p, nil
	}
	if len(m.Owner) < 12 {
		return nil, fmt.Errorf("invalid manager owner")
	}
	id := projectid.New()
	p := &Project{ID: id, Workspace: path, Name: filepath.Base(path), Config: config, Network: m.sharedNetwork(), Volume: m.newProjectVolume(id), Token: core.ID() + core.ID()}
	if err = m.save(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

// addable refuses a project whose files lead out of its workspace, as a start
// would. What else is wrong with them can be put right once it is there.
func addable(p *Project) error {
	file, err := configurationPath(p)
	if err == nil && file != "" {
		configured := *p
		configured.Config = file
		err = preflight(&configured, &trust{})
	}
	if isOutside(err) || p.Config != "" && status.Code(err) == codes.InvalidArgument {
		return err
	}
	return nil
}

func projectView(p *Project) *api.Project {
	return &api.Project{Id: p.ID, Workspace: p.Workspace, Name: p.Name, Config: p.Config, ContainerId: p.ContainerID, RemoteUser: p.RemoteUser, RemoteWorkspace: p.RemoteWorkspace, Error: p.Error, ProvisionState: p.Job.State, ProvisionStep: p.Job.Step, ProvisionAttempt: p.Job.Attempt}
}

// CreateSession operates only on a running project, preparing the requested CLI
// without repeating container provisioning or changing its checkpoint count.
func (m *Manager) CreateSession(ctx context.Context, r *api.CreateRequest) (*api.Session, error) {
	if r.Account == "" {
		return nil, fmt.Errorf("account required; use --account")
	}
	if r.Agent == "" {
		r.Agent = "claude"
	}
	// Preparing the CLI can be a download of hundreds of megabytes.
	ctx, _, end, err := m.begin(ctx, sessionLimit)
	if err != nil {
		return nil, err
	}
	defer end()
	p, err := m.resolve(ctx, r.Workspace)
	if err != nil {
		return nil, err
	}
	if err = m.kubeWake(ctx, p); err != nil {
		return nil, err
	}
	lock := m.projectLock(p.ID)
	lock.Lock()
	defer lock.Unlock()
	p, err = m.resolve(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	conn, client, err := m.client(ctx, p)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err = m.prepareAgent(ctx, p, r.Agent); err != nil {
		return nil, err
	}
	if err = resourceclient.New(conn).EnsureAccount(ctx, r.Account, r.Agent, r.AuthBackend); err != nil {
		return nil, err
	}
	if err = m.connectAccount(ctx, p, r.Account, r.Agent, r.AuthBackend); err != nil {
		return nil, err
	}
	if err = m.syncRuntimePreferences(ctx, client, p.ID); err != nil {
		return nil, err
	}
	v, err := client.Create(ctx, &api.CreateRequest{Workspace: p.RemoteWorkspace, Title: r.Title, Agent: r.Agent, Model: r.Model, ClientId: r.ClientId, Account: r.Account, AuthBackend: r.AuthBackend})
	if err != nil {
		return nil, err
	}
	list, err := client.List(ctx, &api.Empty{})
	if err != nil {
		return nil, err
	}
	p.Sessions = list.Sessions
	for _, s := range p.Sessions {
		s.ProjectId = p.ID
	}
	v.ProjectId = p.ID
	return v, m.save(ctx, p)
}
