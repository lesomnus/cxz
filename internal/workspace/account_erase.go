package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/dockerx"
)

// EraseAccount removes what the installation keeps for an account. Whatever can
// refuse or fail for a reason outside of the Manager is asked first, and the
// login goes last, so a failure leaves an account that still works or is
// erased by the next attempt. Every step does nothing the second time.
func (m *Manager) EraseAccount(ctx context.Context, alias, agent, backend string) error {
	if err := accounts.Validate(alias, agent); err != nil {
		return err
	}
	if _, err := accounts.Resolve(agent, backend); err != nil {
		return err
	}
	if m.Owner == "" {
		return fmt.Errorf("account erasure requires an installed Manager")
	}
	controller, err := m.auxiliaryController()
	if err != nil {
		return err
	}
	if _, err := m.auxiliaryVolume(ctx, alias); err != nil {
		return err
	}
	if err := controller.ForgetAccount(alias); err != nil {
		return err
	}
	// Forgetting cancels old jobs before waiting for their private execution volume.
	lock := m.projectLock("auxiliary:" + alias)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Again: a job that was still running may have made it since.
	volume, err := m.auxiliaryVolume(ctx, alias)
	if err != nil {
		return err
	}
	if volume != "" {
		if _, err := dockerx.Run(ctx, "volume", "rm", volume); err != nil {
			return err
		}
	}
	return accounts.EraseCentral(ctx, m.Root, alias)
}

// auxiliaryVolume is the volume that auxiliary tasks of an account log in to,
// or empty when there is none. On Kubernetes there never is: such tasks run in
// containers of the Manager's Docker engine, which it does not have there.
func (m *Manager) auxiliaryVolume(ctx context.Context, alias string) (string, error) {
	if m.kube != nil {
		return "", nil
	}
	volume := "cxz-" + m.Owner + "-aux-" + alias
	names, err := dockerx.Run(ctx, "volume", "ls", "--format", "{{.Name}}")
	if err != nil {
		return "", err
	}
	if !slices.Contains(strings.Fields(string(names)), volume) {
		return "", nil
	}
	raw, err := dockerx.Run(ctx, "volume", "inspect", volume)
	if err != nil {
		return "", err
	}
	var resources []struct{ Labels map[string]string }
	if json.Unmarshal(raw, &resources) != nil || len(resources) != 1 || resources[0].Labels["cxz.owner"] != m.Owner || resources[0].Labels["cxz.project"] != "auxiliary:"+alias {
		return "", fmt.Errorf("refusing to erase an unowned account authentication volume")
	}
	return volume, nil
}
