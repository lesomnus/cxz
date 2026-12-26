package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The container operations a project's lifecycle is made of, separate from the
// registration that owns them. A project is a registered workspace; its
// container is a thing that can be created, stopped, started and thrown away
// without the project, its sessions or their conversations going anywhere.
// See docs/plans/project-lifecycle-api.md.
//
// The boundary follows the Dev Container lifecycle rather than Docker's, which
// is why creating leaves a container running: `onCreateCommand` and
// `postCreateCommand` run inside the container, so a created-but-never-run
// container could only be produced by starting it and stopping it again. The
// CLI keeps the two sets of hooks apart by itself -- measured in cxz#274 --
// and the start path asks it for an existing container so it cannot do more.

// Precondition is a state the caller has to change before the operation makes
// sense. It is not a failure of the operation.
type Precondition struct{ Message string }

func (e *Precondition) Error() string { return e.Message }
func (e *Precondition) GRPCStatus() *status.Status {
	return status.New(codes.FailedPrecondition, e.Message)
}

// StopContainer leaves the container where it is. The agents are asked to exit
// first, so a session that comes back is a session that stopped rather than one
// that was killed.
func (m *Manager) stopContainer(ctx context.Context, p *Project) (retErr error) {
	defer m.recordFailure(ctx, p, &retErr)
	m.quiesce(ctx, p)
	if m.kube != nil {
		// A pod is not stopped and kept: it is deleted, and its volume kept.
		if err := m.kubeDeletePod(ctx, p); err != nil {
			return err
		}
		p.Asleep = nil // a person's stop is not undone by using the project
		p.Error = ""
		p.Job.State, p.Job.Step = "complete", "stopped"
		p.Job.UpdatedAt = time.Now().UnixMilli()
		return m.save(ctx, p)
	}
	containers, err := m.owned(ctx, p)
	if err != nil {
		return err
	}
	for _, v := range containers {
		if !v.State.Running {
			continue
		}
		if _, err = dockerx.Run(ctx, "stop", "--time", "10", v.ID); err != nil {
			return err
		}
	}
	p.Error = ""
	p.Job.State, p.Job.Step = "complete", "stopped"
	p.Job.UpdatedAt = time.Now().UnixMilli()
	return m.save(ctx, p)
}

// StartContainer starts the container this project already has and boots its
// runtime. It never creates one: a project with nothing to start is a
// precondition for the caller, not a container to be conjured.
//
// A configuration that changed since the container was made is refused rather
// than applied, because it cannot be applied -- the Dev Container CLI reuses
// the container it finds and ignores the difference without a word. Applying it
// means replacing the container, which is the caller's decision to make.
//
// Consent is for what the configuration asks for, which may be asked for the
// first time here: an older cxz may have made the container without asking.
func (m *Manager) startContainer(ctx context.Context, p *Project, agent string, answer answer) (retErr error) {
	defer m.recordFailure(ctx, p, &retErr)
	containers, err := m.owned(ctx, p)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return &Precondition{Message: fmt.Sprintf("project %s has no container to start", p.ID)}
	}
	config, err := m.render(ctx, p, m.projectDir(p))
	if err != nil {
		return err
	}
	if err = config.startable(p, answer); err != nil {
		return err
	}
	if err = m.checkpoint(ctx, p, "start"); err != nil {
		return err
	}
	if err = m.unchanged(ctx, p, config); err != nil {
		return err
	}
	result, err := m.devcontainerUp(ctx, p, config.configFile, m.overrideConfig(p), true)
	if err != nil {
		return err
	}
	p.ContainerID = result.ContainerID
	if agent != "" {
		if err = m.prepareAgent(ctx, p, agent); err != nil {
			return err
		}
	}
	if err = m.boot(ctx, p); err != nil {
		return err
	}
	p.ConfigDigest = config.trust.Digest()
	p.Error = ""
	p.Job.State, p.Job.Step = "complete", "ready"
	p.Job.UpdatedAt = time.Now().UnixMilli()
	return m.save(ctx, p)
}

// RemoveContainer throws the containers away and keeps everything else: the
// registration, the sessions, their conversations, the project's state volume
// and directory. What it removes is what a recreate would have removed anyway.
func (m *Manager) removeContainer(ctx context.Context, p *Project) (retErr error) {
	defer m.recordFailure(ctx, p, &retErr)
	m.quiesce(ctx, p)
	if m.kube != nil {
		if err := m.kubeDeletePod(ctx, p); err != nil {
			return err
		}
		p.ContainerID = ""
		p.Asleep = nil
		p.Error = ""
		p.Job.State, p.Job.Step = "complete", "down"
		p.Job.UpdatedAt = time.Now().UnixMilli()
		return m.save(ctx, p)
	}
	containers, err := m.owned(ctx, p)
	if err != nil {
		return err
	}
	for _, v := range containers {
		if _, err = dockerx.Run(ctx, "rm", "-f", v.ID); err != nil {
			return err
		}
	}
	p.ContainerID = ""
	p.Error = ""
	p.Job.State, p.Job.Step = "complete", "down"
	p.Job.UpdatedAt = time.Now().UnixMilli()
	return m.save(ctx, p)
}

// recordFailure leaves behind what went wrong, the way provisioning does, so a
// container operation that failed is visible rather than only absent from its
// result. A precondition is recorded too: it describes the project's state, and
// the next operation that succeeds retires it (cxz#282).
func (m *Manager) recordFailure(ctx context.Context, p *Project, err *error) {
	if *err == nil {
		return
	}
	p.Job.State = "failed"
	if why := interruptedBy(ctx); why != nil {
		// The command that was cancelled says only that it was killed.
		*err = &interruption{why.code, fmt.Sprintf("%s during %s; start the project again to retry (prompts are never resent)", why.message, p.Job.Step), why.state}
		p.Job.State = why.state
	}
	p.Job.UpdatedAt = time.Now().UnixMilli()
	p.Error = (*err).Error()
	if e := m.save(context.WithoutCancel(ctx), p); e != nil {
		*err = fmt.Errorf("%w; recording failure: %v", *err, e)
	}
}

// owned is every container this manager made for this project, checked for
// ownership so no operation here can touch something it did not create.
func (m *Manager) owned(ctx context.Context, p *Project) ([]dockerx.Container, error) {
	containers, err := dockerx.List(ctx, "label=cxz.owner="+m.Owner, "label=cxz.project="+p.storageID())
	if err != nil {
		return nil, err
	}
	out := make([]dockerx.Container, 0, len(containers))
	for _, v := range containers {
		full, err := dockerx.Owned(ctx, v.ID, m.Owner, p.storageID())
		if err != nil {
			return nil, err
		}
		out = append(out, full)
	}
	return out, nil
}

// quiesce asks the agents to exit. Best effort: a project that cannot answer
// must still be stoppable and removable.
func (m *Manager) quiesce(ctx context.Context, p *Project) {
	conn, client, err := m.client(ctx, p)
	if err != nil {
		return
	}
	defer conn.Close()
	if err = m.stopSessions(ctx, p, client); err != nil {
		fmt.Fprintln(os.Stderr, "stopping sessions:", err)
	}
}

// rendered is the configuration a project would be provisioned with: the file
// the Dev Container CLI is pointed at, the Compose override cxz merges in, and
// the ledger of what all of it asks for -- which is also what identifies it,
// since the digest is taken over the same documents.
//
// Both paths ask for it. Creating acts on it; starting only compares it, so
// that a configuration which changed since the container was made is reported
// instead of being quietly left unapplied.
type rendered struct {
	configFile string
	override   Override
	trust      *trust
}

// startable reports why the configuration as it stands now cannot be applied
// to the container that already exists.
//
// A change is refused rather than applied because starting cannot apply it: the
// CLI reuses the container it finds. Applying means replacing the container,
// which costs the container's own filesystem and is therefore the caller's
// decision. A project with no digest recorded was provisioned before cxz kept
// one, so there is nothing to compare and nothing to refuse.
func (c rendered) startable(p *Project, answer answer) error {
	if err := c.trust.decide(p, answer); err != nil {
		return err
	}
	if p.ConfigDigest != "" && p.ConfigDigest != c.trust.Digest() {
		return &Precondition{Message: "configuration changed since this container was created; recreate the project to apply it"}
	}
	return nil
}

// projectDir is where the manager keeps what it makes for a project.
func (m *Manager) projectDir(p *Project) string {
	return filepath.Join(m.Root, "projects", p.storageID())
}

// render reads the configuration and prepares what cxz adds to it, writing the
// latter to dir.
func (m *Manager) render(ctx context.Context, p *Project, dir string) (rendered, error) {
	var out rendered
	configFile, err := m.provisionConfiguration(p)
	if err != nil {
		return out, err
	}
	configured := *p
	configured.Config = configFile
	seen := &trust{}
	if err = preflight(&configured, seen); err != nil {
		return out, err
	}
	override, err := m.prepareComposeOverride(ctx, &configured, seen, dir)
	if err != nil {
		return out, err
	}
	// Whoever set the installation's template and its shared override agreed to
	// them for the installation. That a project is given what they reach is for
	// the project to say, as they may come to reach it after it said yes to its
	// own. Only what is built into cxz asks for nothing.
	own, err := configurationPath(p)
	if err != nil {
		return out, err
	}
	spec, err := projectconfig.Load(m.Root)
	if err != nil {
		return out, err
	}
	if own != "" || spec.Template != nil {
		seen.judged = true
		roots := []string{p.Workspace}
		if own == "" {
			roots = append(roots, filepath.Dir(configFile))
		}
		m.judge(ctx, p, seen, roots...)
	}
	m.judgeOverride(ctx, p, seen, override)
	return rendered{configFile: configFile, override: override, trust: seen}, nil
}

// judge adds what the configuration that preflight read asks of the host. Paths
// inside roots are the project's own.
func (m *Manager) judge(ctx context.Context, p *Project, t *trust, roots ...string) {
	environ := os.Environ()
	r := m.reach(p, roots...)
	r.devcontainer(t.config, filepath.Dir(t.file))
	t.reaches(fmt.Sprintf("configuration %q:", t.file), r.found)
	if len(t.compose) == 0 {
		return
	}
	r.found = nil
	project := p.storageID()
	if len(m.Owner) >= 12 {
		project = composeProjectName(m.Owner, project)
	}
	model, err := composeModel(ctx, t.compose, project, environ)
	if err != nil {
		// Whether it is wrong is for Compose to say, which may be another
		// version. The error may quote the files, and so stays out of this.
		r.unclear("", "Compose files that cxz cannot resolve", t.compose)
	} else {
		t.model = model
		r.compose(model)
		m.composeReads(p, r, t.compose, model)
	}
	t.reaches(fmt.Sprintf("configuration %q, as Compose resolves it:", t.compose[0]), r.found)
}

// overrideLabel is where the findings of the shared override are said to be from.
const overrideLabel = "the installation's shared Compose override:"

// judgeOverride adds what the shared override gives the container beyond what
// its configuration was already judged for. It is judged as merged: half of a
// mount may be in either.
func (m *Manager) judgeOverride(ctx context.Context, p *Project, t *trust, override Override) {
	r := m.reach(p, p.Workspace, filepath.Dir(t.file))
	if override.ComposeFile == "" {
		if len(override.Image.Mounts) > 0 {
			mounts := make([]any, len(override.Image.Mounts))
			for i, v := range override.Image.Mounts {
				mounts[i] = v
			}
			r.devcontainer(map[string]any{"mounts": mounts}, filepath.Dir(t.file))
		}
		t.reaches(overrideLabel, r.found)
		return
	}
	project := composeProjectName(m.Owner, p.storageID())
	environ := os.Environ()
	model, err := composeModel(ctx, append(slices.Clone(t.compose), override.ComposeFile), project, environ)
	if err != nil {
		// The file's own name is of one rendering, and not for an answer.
		r.unclear("", "Compose files that cxz cannot resolve with the shared override", t.compose)
		t.reaches(overrideLabel, r.found)
		return
	}
	r.compose(model)
	had := m.reach(p, r.roots...)
	before := t.model
	if before == nil {
		// It was not judged. One that cannot be resolved had nothing.
		before, _ = composeModel(ctx, t.compose, project, environ)
	}
	had.compose(before)
	t.reaches(overrideLabel, slices.DeleteFunc(r.found, func(a access) bool {
		return slices.ContainsFunc(had.found, func(b access) bool { return a.what == b.what && place(a.at) == place(b.at) })
	}))
	// The container is made from the image that is left after the merge. The
	// built-in template's is not looked at, unless this puts another in its place.
	service, _ := t.config["service"].(string)
	for _, key := range []string{"image", "build"} {
		was, _ := dig(before, "services", service, key)
		is, _ := dig(model, "services", service, key)
		t.judged = t.judged || !reflect.DeepEqual(was, is)
	}
	t.model = model
}

// place is a pointer without the indices of its lists, which a merge renumbers.
func place(at string) string {
	parts := strings.Split(at, "/")
	for i, v := range parts {
		if _, err := strconv.Atoi(v); err == nil {
			parts[i] = "*"
		}
	}
	return strings.Join(parts, "/")
}

// composeReads adds the files outside the workspace that become part of the
// model: what is included or extended, and the variables of a .env. Nothing in
// the model says where its parts are from, and the Manager can read more than
// whoever named them. An answer is for the model, which is what they say.
func (m *Manager) composeReads(p *Project, r *reach, files []string, model map[string]any) {
	add := func(name string) {
		what := doesRead + ": " + quote(name)
		if !slices.ContainsFunc(r.found, func(a access) bool { return a.what == what }) {
			r.add("", what, model)
		}
	}
	dir, err := os.MkdirTemp("", "cxz-compose-")
	if err == nil {
		defer os.RemoveAll(dir)
		c := &composeCopy{workspace: p.Workspace, dir: dir, own: func(name string) bool { return m.madeFor(p, name) }, seen: map[string]bool{}, outside: add}
		for _, file := range files {
			if !c.own(file) && inWorkspace(p.Workspace, file) != nil {
				add(followed(file)) // What it names is in the model, where that matters.
				continue
			}
			if err = c.add(file, []string{filepath.Dir(files[0])}); err != nil {
				break
			}
		}
	}
	if err != nil {
		r.unclear("", "files that the Compose files are made of", model)
	}
}

func (m *Manager) reach(p *Project, roots ...string) *reach {
	r := &reach{workspace: p.Workspace, roots: roots, env: os.LookupEnv}
	for _, v := range []string{m.StateVolume, m.ToolsVolume} {
		if v != "" {
			r.volumes = append(r.volumes, v)
		}
	}
	if len(m.Owner) >= 12 {
		r.volumes = append(r.volumes, "cxz-"+m.Owner[:12]+"-", "cxz-"+m.Owner+"-")
	}
	return r
}

// unchanged renders once more, immediately before the files are used, and
// refuses to go on if they are not what was decided on. The CLI and Compose
// read them by name, so this is as close as it gets; see docs/security.md.
func (m *Manager) unchanged(ctx context.Context, p *Project, was rendered) error {
	dir, err := os.MkdirTemp(filepath.Join(m.Root, "projects"), askPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	now, err := m.render(ctx, p, dir)
	if err != nil {
		return err
	}
	before, err := was.trust.consent()
	if err != nil {
		return err
	}
	after, err := now.trust.consent()
	if err != nil {
		return err
	}
	if before != after || was.trust.Digest() != now.trust.Digest() || !bytes.Equal(was.trust.raw, now.trust.raw) {
		return &Precondition{Message: "the configuration changed while the project was starting; start it again"}
	}
	return nil
}

// overrideConfig is the configuration cxz rendered for the container that
// exists, written when it was created. Starting applies what the container was
// made with; a change to the source configuration is refused above, not
// silently rendered into a file the CLI then ignores.
func (m *Manager) overrideConfig(p *Project) string {
	return filepath.Join(m.projectDir(p), "devcontainer.json")
}

// containerState is derived from what was collected, every time it is asked,
// and is written down nowhere. A project resource exists whether or not a
// container does; what the container is doing is a fact about the container, so
// it is read from the container.
//
// `unknown` is the answer when Docker could not be asked. It used to be
// `absent`: the look and the absence shared a value, so a daemon hiccup read as
// "this project has no container" -- and `reconcile` would then clear the
// recorded container id to match. A conclusion stored in place of what was
// observed is the same mistake cxz#282 cost an hour of a wrong error on the
// project page.
func containerState(p *Project, inventory []dockerx.Container, lookErr error) string {
	if lookErr != nil {
		return "unknown"
	}
	for _, v := range inventory {
		// The labels, not the recorded id: the id is what cxz last acted on,
		// the labels are what the container says it is.
		if v.Config.Labels["cxz.project"] != p.storageID() || v.Config.Labels["devcontainer.local_folder"] != p.Workspace {
			continue
		}
		if v.State.Running {
			return "running"
		}
		return "stopped"
	}
	return "absent"
}

// Container names are observations, not manifest state: external renames must
// be reflected without another provisioning operation.
func containerName(p *Project, inventory []dockerx.Container, lookErr error) string {
	if lookErr != nil {
		return ""
	}
	for _, container := range inventory {
		if container.Config.Labels["cxz.project"] == p.storageID() && container.Config.Labels["devcontainer.local_folder"] == p.Workspace {
			return strings.TrimPrefix(container.Name, "/")
		}
	}
	return ""
}

// The runtime API entry points. They resolve the project, take its lock and
// answer with a receipt, the way Open and Down do -- the operations above are
// what they run once the project is settled.

func (m *Manager) StopContainer(ctx context.Context, r *api.ProjectRequest) (*api.Receipt, error) {
	return m.containerOp(ctx, r, "stop", (*Manager).stopContainer, "stopped")
}

// containerOp does not wait for a start or a build that is running: asking for
// the container to stop or go is how a person ends one, now that leaving it
// does not.
func (m *Manager) containerOp(ctx context.Context, r *api.ProjectRequest, name string, op func(*Manager, context.Context, *Project) error, status string) (*api.Receipt, error) {
	p, err := m.resolve(ctx, r.Workspace)
	if err != nil {
		return nil, err
	}
	why := &interruption{codes.Aborted, "interrupted by a request to " + name + " the container", "interrupted"}
	return m.operate(ctx, r, p.ID, operationKind{name: name, limit: containerLimit}, why, func(ctx context.Context, p *Project) (*api.Receipt, error) {
		if err := op(m, ctx, p); err != nil {
			return nil, err
		}
		return &api.Receipt{Status: status}, nil
	})
}
