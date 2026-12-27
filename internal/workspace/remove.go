package workspace

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/mcpconfig"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceid"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/wisp"
	"google.golang.org/grpc/codes"
)

// RemoveProject never follows workspace or user-configured mount paths. Only
// cxz-owned Docker resources and paths beneath managed state are removed.
func (m *Manager) RemoveProject(ctx context.Context, id string, sessions []string) error {
	return m.removeProject(ctx, id, sessions, dockerx.Run)
}

// forgetConversations drops a removed project's searchable record. The index
// is derived from storage that is going away, so leaving it would be a copy of
// something that no longer exists.
//
// By project and by session, because which of the two finds a row depends on
// who indexed it: events streaming through the manager name only the session,
// while the seed that walks stored events names the project as well. Forgetting
// by project alone left a purged project's conversations searchable whenever the
// seed had not reached them yet. See cxz#268.
func (m *Manager) forgetConversations(ctx context.Context, project string, sessions []string) {
	if m.Conversations == nil || project == "" {
		return
	}
	if err := m.Conversations.ForgetProject(ctx, project); err != nil {
		fmt.Fprintln(os.Stderr, "conversation index:", err)
	}
	for _, session := range sessions {
		if err := m.Conversations.Forget(ctx, session); err != nil {
			fmt.Fprintln(os.Stderr, "conversation index:", err)
		}
	}
}

func (m *Manager) removeProject(ctx context.Context, id string, sessions []string, run removalDocker) error {
	if !assets.ValidID(id) || m.Owner == "" {
		return fmt.Errorf("invalid project removal scope")
	}
	// Collected as the removal goes, because the project's own sessions are
	// read from its record below and the archived ones arrive as an argument.
	forget := append([]string(nil), sessions...)
	defer func() { m.forgetConversations(ctx, id, forget) }()
	if err := m.interruptProvisioning(ctx, id, &interruption{codes.Aborted, "interrupted because the project is being erased", "interrupted"}); err != nil {
		return err
	}
	lock := m.projectLock(id)
	lock.Lock()
	defer lock.Unlock()
	m.dockerMu.Lock()
	defer m.dockerMu.Unlock()
	projects, err := m.all(ctx)
	if err != nil {
		return err
	}
	storage := id
	for _, p := range projects {
		if p.ID == id {
			storage = p.storageID()
		}
	}
	ids := map[string]bool{}
	for _, session := range sessions {
		ids[session] = true
	}
	for _, p := range projects {
		if p.ID == id {
			for _, s := range p.Sessions {
				forget = append(forget, s.Id)
			}
			if m.kube != nil {
				if err := m.kubeRemove(ctx, p); err != nil {
					return err
				}
			} else if p.ContainerID != "" {
				containers, err := run(ctx, "container", "ls", "-a", "-q", "--no-trunc")
				if err != nil {
					return err
				}
				for _, container := range strings.Fields(string(containers)) {
					if container == p.ContainerID {
						if _, err := inspectRemoval(ctx, run, "container", container, m.Owner, storage); err != nil {
							return err
						}
					}
				}
			}
			if p.Volume != "" {
				volumes, err := run(ctx, "volume", "ls", "-q")
				if err != nil {
					return err
				}
				for _, volume := range strings.Fields(string(volumes)) {
					if volume == p.Volume {
						if _, err := inspectRemoval(ctx, run, "volume", volume, m.Owner, storage); err != nil {
							return err
						}
					}
				}
			}
			for _, s := range p.Sessions {
				ids[s.Id] = true
			}
		}
	}
	for session := range ids {
		if !assets.ValidID(session) {
			return fmt.Errorf("invalid session removal scope")
		}
	}
	if m.kube == nil {
		if err := removeProjectDocker(ctx, run, m.Owner, storage, m.Container); err != nil {
			return err
		}
	}
	// Serialize with cached stream writes and block late frames from recreating
	// history or derived summaries after removal. These guards contain no content.
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if m.removedSessions == nil {
		m.removedSessions = map[string]bool{}
	}
	for session := range ids {
		m.removedSessions[session] = true
	}
	if store := m.telemetryClient(); store != nil {
		var eraseIDs []string
		for session := range ids {
			eraseIDs = append(eraseIDs, hex.EncodeToString(resourceid.Bytes(8, session)))
		}
		if err := store.EraseMany(ctx, eraseIDs); err != nil {
			return err
		}
		if err := m.eraseTelemetry(ctx, id, ""); err != nil {
			return err
		}
	}
	aux, err := m.auxiliaryController()
	if err != nil {
		return err
	}
	for session := range ids {
		if err := aux.Forget(session); err != nil {
			return err
		}
	}
	if storage != id {
		if err := accounts.RevokeProjectGrants(m.Root, storage); err != nil {
			return err
		}
	}
	if err := accounts.RevokeProjectGrants(m.Root, id); err != nil {
		return err
	}
	if err := mcpconfig.ForgetProject(m.Root, id); err != nil {
		return err
	}
	if err := skillconfig.ForgetProject(m.Root, id); err != nil {
		return err
	}
	root, err := os.OpenRoot(m.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	for session := range ids {
		if err := assets.RemoveSession(ctx, filepath.Join(m.Root, "assets"), id, session); err != nil {
			return err
		}
	}
	if storage != id {
		if err := root.RemoveAll(filepath.Join("assets", "exports", storage)); err != nil {
			return err
		}
	}
	if err := root.RemoveAll(filepath.Join("assets", "exports", id)); err != nil {
		return err
	}
	if _, err := os.Lstat(wisp.HostSecretsMount); err == nil {
		if err := wisp.CheckSecretRoot(wisp.HostSecretsMount); err != nil {
			return err
		}
		secrets, err := os.OpenRoot(wisp.HostSecretsMount)
		if err != nil {
			return err
		}
		err = secrets.RemoveAll(storage)
		secrets.Close()
		if err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	// The manifest is removed before the database row, so startup cannot restore
	// deleted intent. Registry rows remain until all cleanup succeeds for retries.
	if err := root.RemoveAll(filepath.Join("projects", storage)); err != nil {
		return err
	}
	tx, err := m.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for session := range ids {
		for _, table := range []string{"events", "history_floors"} {
			var exists int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&exists); err != nil {
				return err
			}
			if exists > 0 {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE session_id=?", session); err != nil {
					return err
				}
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM projects WHERE id=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

type removalDocker func(context.Context, ...string) ([]byte, error)
type removalResource struct {
	ID         string `json:"Id"`
	Name       string
	Labels     map[string]string
	Config     struct{ Labels map[string]string }
	Containers map[string]struct{ Name string }
}

func inspectRemoval(ctx context.Context, run removalDocker, kind, id, owner, project string) (removalResource, error) {
	var v []removalResource
	b, err := run(ctx, kind, "inspect", id)
	if err != nil {
		return removalResource{}, err
	}
	if err := json.Unmarshal(b, &v); err != nil || len(v) != 1 {
		return removalResource{}, fmt.Errorf("invalid %s inventory", kind)
	}
	labels := v[0].Labels
	if kind == "container" {
		labels = v[0].Config.Labels
	}
	if labels["cxz.owner"] != owner || labels["cxz.project"] != project {
		return removalResource{}, fmt.Errorf("refusing unowned %s %s", kind, id)
	}
	return v[0], nil
}

func removeProjectDocker(ctx context.Context, run removalDocker, owner, project, manager string) error {
	inventory := map[string][]string{}
	for _, kind := range []string{"container", "volume", "network"} {
		args := []string{kind, "ls", "-q", "--filter", "label=cxz.owner=" + owner, "--filter", "label=cxz.project=" + project}
		if kind == "container" {
			args = append(args, "-a")
		}
		b, err := run(ctx, args...)
		if err != nil {
			return err
		}
		inventory[kind] = strings.Fields(string(b))
		for _, id := range inventory[kind] {
			if _, err := inspectRemoval(ctx, run, kind, id, owner, project); err != nil {
				return err
			}
		}
	}
	for _, kind := range []string{"container", "volume", "network"} {
		for _, id := range inventory[kind] {
			// Recheck ownership immediately before each destructive operation.
			v, err := inspectRemoval(ctx, run, kind, id, owner, project)
			if err != nil {
				return err
			}
			if kind == "network" {
				for endpoint, c := range v.Containers {
					// Legacy dedicated networks may still connect the manager. Never detach
					// foreign/user endpoints or the installation's shared workspace network.
					if c.Name != manager && endpoint != manager && c.Name != "cxz-"+owner+"-docker" {
						return fmt.Errorf("project network %s still has endpoint %s; disconnect it before retrying", id, c.Name)
					}
					if _, err := inspectRemoval(ctx, run, "container", endpoint, owner, ""); err != nil {
						return err
					}
					if _, err := run(ctx, "network", "disconnect", id, endpoint); err != nil {
						return err
					}
				}
			}
			args := []string{kind, "rm"}
			if kind == "container" {
				args = append(args, "-f")
			}
			args = append(args, id)
			if _, err := run(ctx, args...); err != nil {
				return fmt.Errorf("remove project %s %s: %w", kind, id, err)
			}
		}
	}
	if err := removeCommandHistory(ctx, run, owner, project); err != nil {
		return err
	}
	return removeComposeNetworks(ctx, run, owner, project)
}

// removeCommandHistory removes the shell history the built-in devcontainer keeps
// for the project. Compose made its volume, so it has Compose's labels and none
// of cxz's, and is found by the name cxz gave the Compose project. Every other
// volume of that Compose project stays: one that a repository's own file
// declares is somebody's data, and the caches are the whole machine's.
func removeCommandHistory(ctx context.Context, run removalDocker, owner, project string) error {
	if len(owner) < 12 {
		return nil
	}
	const declared = "command.history"
	compose := composeProjectName(owner, project)
	b, err := run(ctx, "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+compose)
	if err != nil {
		return err
	}
	name := compose + "_" + declared
	if !slices.Contains(strings.Fields(string(b)), name) {
		return nil
	}
	var v []removalResource
	raw, err := run(ctx, "volume", "inspect", name)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &v) != nil || len(v) != 1 {
		return fmt.Errorf("invalid volume inventory")
	}
	if v[0].Labels["com.docker.compose.project"] != compose || v[0].Labels["com.docker.compose.volume"] != declared {
		return fmt.Errorf("refusing volume %s, which is not the project's shell history", name)
	}
	if _, err := run(ctx, "volume", "rm", name); err != nil {
		return fmt.Errorf("remove project volume %s: %w", name, err)
	}
	return nil
}

// removeComposeNetworks removes the networks Compose made for a compose
// project, its default among them. Compose labels them with its own project
// name only, not cxz's labels, so they are found by the name cxz gave the
// Compose project, which is this installation's and this project's alone. A
// network something is still attached to is not removed.
func removeComposeNetworks(ctx context.Context, run removalDocker, owner, project string) error {
	if len(owner) < 12 {
		return nil
	}
	name := composeProjectName(owner, project)
	b, err := run(ctx, "network", "ls", "-q", "--filter", "label=com.docker.compose.project="+name)
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(string(b)) {
		var v []removalResource
		raw, err := run(ctx, "network", "inspect", id)
		if err != nil {
			return err
		}
		if json.Unmarshal(raw, &v) != nil || len(v) != 1 {
			return fmt.Errorf("invalid network inventory")
		}
		if v[0].Labels["com.docker.compose.project"] != name {
			return fmt.Errorf("refusing network %s of another Compose project", id)
		}
		for _, c := range v[0].Containers {
			return fmt.Errorf("project network %s still has endpoint %s; disconnect it before retrying", id, c.Name)
		}
		if _, err := run(ctx, "network", "rm", id); err != nil {
			return fmt.Errorf("remove project network %s: %w", id, err)
		}
	}
	return nil
}

// composeProjectName is the Compose project a compose devcontainer runs as.
func composeProjectName(owner, project string) string {
	return projectid.ComposeName(owner, project)
}
