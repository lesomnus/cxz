package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// syncSkills delivers only what this project's sessions are meant to see:
// every skill one of them may see, and the plan saying which session gets
// which. Resolving before the push is what keeps a library the installation
// shares from arriving everywhere: an unactivated skill costs the project
// nothing, not even the bytes. Neither does one that the project has already.
func (m *Manager) syncSkills(ctx context.Context, client api.SessionsClient, project string) error {
	if to, ok := client.(skillconfig.Deliverer); ok {
		if err := m.deliverSkills(ctx, to, project); status.Code(err) != codes.Unimplemented {
			return err
		}
	}
	m.skillsMu.Lock()
	bundle, plan, left, err := skillconfig.BundleFor(m.Root, project)
	m.skillsMu.Unlock()
	if err != nil {
		return err
	}
	b, err := json.Marshal(bundle)
	if err != nil {
		return err
	}
	if _, err = client.SyncSkills(ctx, &api.SyncSkillsInput{Bundle: b, Plan: plan}); err == nil && len(left) > 0 {
		// Its sessions go on with the others: a runtime updates only once they are
		// quiet, and this must not be what keeps them from being used.
		fmt.Fprintf(os.Stderr, "skills: project %s: its runtime is of an older cxz that takes 512 files and 2 MiB of skills together, and does not have %s; it gets them once the project's runtime is updated\n", project, strings.Join(left, ", "))
	}
	return err
}

// deliverSkills brings a project the contents it does not have. The library is
// read a skill at a time, and may change meanwhile, so what was offered is
// offered again until nothing is missing.
func (m *Manager) deliverSkills(ctx context.Context, to skillconfig.Deliverer, project string) error {
	for range 4 {
		m.skillsMu.Lock()
		offer, left, err := skillconfig.OfferFor(m.Root, project)
		m.skillsMu.Unlock()
		if err != nil {
			return err
		}
		if len(left) > 0 {
			fmt.Fprintf(os.Stderr, "skills: project %s has more on than the %d files and %s that a project may have, and does not get %s; turn some off\n", project, skillconfig.MaxProjectFiles, skillconfig.SizeText(skillconfig.MaxProjectBytes), strings.Join(left, ", "))
		}
		missing, err := to.OfferSkills(ctx, offer)
		if err != nil || len(missing) == 0 {
			return err
		}
		for _, v := range offer.Skills {
			if !slices.Contains(missing, v.Digest) {
				continue
			}
			missing = slices.DeleteFunc(missing, func(d string) bool { return d == v.Digest })
			m.skillsMu.Lock()
			files, err := skillconfig.Offering(m.Root, v)
			m.skillsMu.Unlock()
			if errors.Is(err, skillconfig.ErrChanged) {
				break
			}
			if err != nil {
				return err
			}
			if err = to.SendSkill(ctx, v.Digest, files); err != nil {
				return fmt.Errorf("deliver the skill %s: %w", v.Name, err)
			}
		}
	}
	return status.Error(codes.Aborted, "the skills kept changing while they were delivered; try again")
}

// UploadSkill takes an archive ahead of the call that names it.
func (m *Manager) UploadSkill(_ context.Context, size int64, r io.Reader) (*api.SkillArchive, error) {
	return m.skillStage.Put("", size, r)
}

func (m *Manager) skillSources() skillsource.Sources {
	return skillsource.Sources{Fetcher: m.skillFetcher, Stage: m.skillStage}
}

// skillScope turns the handles a caller used into the scope the installation's
// settings are keyed by. A session is seen within its own project, whatever
// project the caller also named.
func (m *Manager) skillScope(ctx context.Context, project, session string) (skillconfig.Scope, error) {
	if session != "" {
		p, err := m.sessionProject(ctx, session)
		if err != nil {
			return skillconfig.Scope{}, err
		}
		return skillconfig.Scope{Project: p.ID, Session: session}, nil
	}
	id, err := m.projectScope(ctx, project)
	return skillconfig.Scope{Project: id}, err
}

func (m *Manager) skillRecord(name string, s skillconfig.Skill) *api.SkillRecord {
	return &api.SkillRecord{Id: s.ID, Name: name, Description: s.Description, Digest: s.Digest, Enabled: s.Enabled, Hub: s.Hub, Source: skillsource.Of(s.Source), Dropped: skillconfig.Dropped(m.Root, name), CreatedMs: s.Created, UpdatedMs: s.Updated}
}

func activationRecord(a skillconfig.Activation) *api.SkillActivationRecord {
	return &api.SkillActivationRecord{Id: a.ID, Skill: a.Skill, Project: a.Project, Session: a.Session, Enabled: a.Enabled, CreatedMs: a.Created, UpdatedMs: a.Updated}
}

func (m *Manager) ListSkills(ctx context.Context, _ *api.Empty) (*api.SkillRecords, error) {
	m.skillsMu.Lock()
	skills, activations, err := skillconfig.Records(m.Root)
	m.skillsMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := &api.SkillRecords{}
	for name, s := range skills {
		out.Skills = append(out.Skills, m.skillRecord(name, s))
	}
	for _, a := range activations {
		out.Activations = append(out.Activations, activationRecord(a))
	}
	return out, nil
}

func (m *Manager) PutSkill(ctx context.Context, r *api.SkillPutInput) (*api.SkillPutReply, error) {
	// A slow server holds up nobody else's change.
	name, files, from, err := m.skillSources().Contents(ctx, r)
	if err != nil {
		return nil, err
	}
	var created bool
	s, err := changeSkill(m, ctx, "", func() (skillconfig.Skill, error) {
		s, c, err := skillconfig.PutFrom(m.Root, name, files, from, skillconfig.Expect{New: r.Add, Updated: r.UpdatedMs})
		created = c
		if errors.Is(err, skillconfig.ErrExists) {
			err = status.Error(codes.AlreadyExists, err.Error())
		}
		if errors.Is(err, skillconfig.ErrChanged) {
			err = status.Error(codes.Aborted, err.Error())
		}
		if err == nil && r.Hub {
			s, err = skillconfig.SetHub(m.Root, name, true)
		}
		return s, err
	})
	if err != nil {
		return nil, err
	}
	return &api.SkillPutReply{Skill: m.skillRecord(name, s), Created: created}, nil
}

func (m *Manager) InspectSkill(ctx context.Context, r *api.SkillArchive) (*api.SkillInspection, error) {
	return m.skillSources().Inspect(ctx, r)
}

func (m *Manager) SetSkillEnabled(ctx context.Context, r *api.SkillEnabledInput) (*api.SkillRecord, error) {
	if r.Hub != nil {
		// Whose a skill is reaches no project, so marking one pushes nothing.
		m.skillsMu.Lock()
		s, err := skillconfig.SetHub(m.Root, r.Name, *r.Hub)
		m.skillsMu.Unlock()
		if err != nil {
			return nil, err
		}
		if s.Enabled == r.Enabled {
			return m.skillRecord(r.Name, s), nil
		}
	}
	s, err := changeSkill(m, ctx, "", func() (skillconfig.Skill, error) {
		return skillconfig.SetEnabled(m.Root, r.Name, r.Enabled)
	})
	if err != nil {
		return nil, err
	}
	return m.skillRecord(r.Name, s), nil
}

func (m *Manager) EraseSkill(ctx context.Context, r *api.SkillNameInput) (*api.SkillRecord, error) {
	s, err := changeSkill(m, ctx, "", func() (skillconfig.Skill, error) {
		return skillconfig.Erase(m.Root, r.Name)
	})
	if err != nil {
		return nil, err
	}
	return m.skillRecord(r.Name, s), nil
}

func (m *Manager) GetSkill(ctx context.Context, r *api.SkillGetInput) (*api.SkillFiles, error) {
	m.skillsMu.Lock()
	files, digest, err := skillconfig.Get(m.Root, r.Name)
	m.skillsMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := &api.SkillFiles{Name: r.Name, Digest: digest}
	for _, f := range files {
		out.Files = append(out.Files, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return out, nil
}

func (m *Manager) SetSkillActivation(ctx context.Context, r *api.SkillActivationInput) (*api.SkillActivationRecord, error) {
	scope, err := m.skillScope(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	if scope.Project == "" {
		return nil, fmt.Errorf("a skill decision needs a project or a session")
	}
	a, err := changeSkill(m, ctx, scope.Project, func() (skillconfig.Activation, error) {
		return skillconfig.Activate(m.Root, r.Skill, scope, r.Enabled)
	})
	if err != nil {
		return nil, err
	}
	return activationRecord(a), nil
}

func (m *Manager) PatchSkillActivation(ctx context.Context, r *api.SkillActivationPatchInput) (*api.SkillActivationRecord, error) {
	m.skillsMu.Lock()
	a, err := skillconfig.SetActivation(m.Root, r.Id, r.Enabled)
	m.skillsMu.Unlock()
	if errors.Is(err, skillconfig.ErrLimit) {
		err = status.Error(codes.FailedPrecondition, err.Error())
	}
	if err != nil {
		return nil, err
	}
	m.pushSkillsReported(ctx, a.Project)
	return activationRecord(a), nil
}

func (m *Manager) EraseSkillActivation(ctx context.Context, r *api.SkillActivationEraseInput) (*api.SkillActivationRecord, error) {
	scope := skillconfig.Scope{}
	if r.Id == "" {
		var err error
		if scope, err = m.skillScope(ctx, r.Project, r.Session); err != nil {
			return nil, err
		}
	}
	m.skillsMu.Lock()
	a, err := skillconfig.EraseActivation(m.Root, r.Id, r.Skill, scope)
	m.skillsMu.Unlock()
	if errors.Is(err, skillconfig.ErrLimit) {
		err = status.Error(codes.FailedPrecondition, err.Error())
	}
	if err != nil {
		return nil, err
	}
	m.pushSkillsReported(ctx, a.Project)
	return activationRecord(a), nil
}

func (m *Manager) ResolveSkills(ctx context.Context, r *api.SkillsInput) (*api.SkillsReply, error) {
	scope, err := m.skillScope(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	listing, err := skillconfig.List(m.Root, scope)
	if err != nil {
		return nil, err
	}
	out := &api.SkillsReply{}
	for _, e := range listing.Entries {
		out.Entries = append(out.Entries, &api.SkillEntry{
			Name: e.Name, Description: e.Description, Digest: e.Digest, Hub: e.Hub, Source: skillsource.Of(e.Source), Dropped: skillconfig.Dropped(m.Root, e.Name),
			Override: e.Override, SessionOverride: e.SessionOverride, Effective: e.Effective,
		})
	}
	return out, nil
}

// SyncSkills is answered by a project container, not by a manager: the manager
// is the side that calls it.
func (m *Manager) SyncSkills(context.Context, *api.SyncSkillsInput) (*api.Receipt, error) {
	return nil, fmt.Errorf("skills are delivered to a project, not to a manager")
}

// changeSkill saves a change and then pushes it to the projects it reaches --
// project, or every one when the change is the installation's -- because a
// change decides what a project may see; leaving it until something else
// happens to sync would mean a skill is switched on and not there. Changes are
// serialized: a put writes files and the index, and two at once would lose one.
// The change is saved either way; a project that could not be told gets it when
// it next starts a session.
func changeSkill[T any](m *Manager, ctx context.Context, project string, change func() (T, error)) (T, error) {
	m.skillsMu.Lock()
	out, err := change()
	m.skillsMu.Unlock()
	if errors.Is(err, skillconfig.ErrLimit) {
		err = status.Error(codes.FailedPrecondition, err.Error())
	}
	if err != nil {
		return out, err
	}
	m.pushSkillsReported(ctx, project)
	return out, nil
}

func (m *Manager) pushSkillsReported(ctx context.Context, project string) {
	if failed := m.pushSkills(ctx, project); len(failed) > 0 {
		fmt.Fprintf(os.Stderr, "skills: projects needing a retry: %s\n", strings.Join(failed, ", "))
	}
}

// projectScope turns the handle a caller used into the project id the
// installation's settings are keyed by. An empty handle is the installation
// itself, and stays empty.
func (m *Manager) projectScope(ctx context.Context, handle string) (string, error) {
	if handle == "" {
		return "", nil
	}
	p, err := m.resolve(ctx, handle)
	if err != nil {
		return "", err
	}
	return p.ID, nil
}

// pushSkills refreshes running projects, or just one when the change was
// scoped to it. Names that could not be reached are reported rather than
// failing the change, which is already saved. A project that is not running
// gets its skills when it next starts a session.
func (m *Manager) pushSkills(ctx context.Context, project string) []string {
	projects, err := m.all(ctx)
	if err != nil {
		return []string{err.Error()}
	}
	var failed []string
	for _, p := range projects {
		if p.ContainerID == "" || (project != "" && p.ID != project) {
			continue
		}
		if !m.projectRunning(ctx, p) {
			continue
		}
		conn, client, err := m.client(ctx, p)
		if err == nil {
			// A runtime older than the push is not a failure: it gets its
			// skills when it updates. Reaching it at all is another matter.
			if err = m.syncSkills(ctx, client, p.ID); unsupportedByRuntime(err) {
				err = nil
			}
			conn.Close()
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", p.Name, err))
		}
	}
	return failed
}

// projectRunning is whether a project's runtime is there to be told: its
// container on Docker, its pod on Kubernetes.
func (m *Manager) projectRunning(ctx context.Context, p *Project) bool {
	if m.kube != nil {
		pod, err := m.kubePod(ctx, p)
		return err == nil && pod != nil && pod.ready()
	}
	v, err := dockerx.Owned(ctx, p.ContainerID, m.Owner, p.storageID())
	return err == nil && v.State.Running
}
