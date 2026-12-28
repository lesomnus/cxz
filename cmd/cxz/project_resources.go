//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

// resourceApplies are the ways to apply a project's resources to its pod.
var resourceApplies = map[string]api.ProjectResourcesApply{
	"in-place":  api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE,
	"when-idle": api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE,
	"now":       api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_NOW,
	"cancel":    api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_NONE,
}

// resizeWait is how long a change waits for the node to have done it, which
// takes a second or two where nothing is in the way.
var resizeWait = 10 * time.Second

// `resources` shows the CPU and memory of a project on Kubernetes, and with a
// flag changes them or says what to do about the pod that runs.
func projectResourcesCommand() *xli.Command {
	return &xli.Command{Name: "resources", Brief: "Show or change the CPU and memory of a Kubernetes project; the pod that runs is not restarted for it unless you ask", Args: arg.Args{projectArg("PROJECT", false)},
		Flags: flg.Flags{
			&flg.String{Name: "requests", Brief: "CPU and memory to reserve, such as cpu=500m,memory=2Gi; one not named keeps its value and cpu= unsets it. inherit uses the installation's"},
			&flg.String{Name: "limits", Brief: "The most CPU and memory it may use, written the same way"},
			&flg.String{Name: "apply", Brief: "What to do about the pod that runs: in-place gives it the saved values without a restart, as a change does by itself; when-idle also replaces it once the project is idle, if it has to be; now replaces it, interrupting its sessions; cancel stops trying"},
		},
		Handler: withConnection(func(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
			target := arg.MustGet[string](c, "PROJECT")
			if goesRemote(ctx, c) {
				_, target = multiclient.Split(target)
			}
			requests, hasRequests := flg.Get[string](c, "requests")
			limits, hasLimits := flg.Get[string](c, "limits")
			how, hasApply := flg.Get[string](c, "apply")
			apply, ok := resourceApplies[how]
			if hasApply && !ok {
				return fmt.Errorf("--apply: %q is not one of %s", how, strings.Join(slices.Sorted(maps.Keys(resourceApplies)), ", "))
			}
			v, err := client.GetProjectResources(ctx, &api.ProjectResourcesInput{Workspace: target})
			if err != nil {
				return err
			}
			if hasRequests || hasLimits || hasApply {
				change := &api.ProjectResourcesChange{Workspace: target, ClientId: core.ID(), Apply: apply}
				if hasRequests {
					if change.Requests, err = resourceChange("requests", requests, v.Requests); err != nil {
						return err
					}
				}
				if hasLimits {
					if change.Limits, err = resourceChange("limits", limits, v.Limits); err != nil {
						return err
					}
				}
				if v, err = client.SetProjectResources(ctx, change); err != nil {
					return err
				}
				// Accepted is not done. What it shows is how far it is by then.
				for end := time.Now().Add(resizeWait); v.State == api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_PROGRESS && time.Now().Before(end); {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(resizeWait / 20):
					}
					if v, err = client.GetProjectResources(ctx, &api.ProjectResourcesInput{Workspace: target}); err != nil {
						return err
					}
				}
			}
			return writeProjectResources(c, v)
		})}
}

// resourceChange reads a flag over what the project has: the call names all of
// the project's own values, and a flag only those that a person thinks of.
func resourceChange(name, flag string, now *api.ProjectResourceMap) (*api.ProjectResourceMapChange, error) {
	if flag == "inherit" {
		return &api.ProjectResourceMapChange{Inherit: true}, nil
	}
	values := map[string]string{}
	from := now.GetProject()
	if now.GetInherited() {
		from = now.GetInstallation()
	}
	for _, k := range []string{"cpu", "memory"} {
		if v, ok := from[k]; ok {
			values[k] = v
		}
	}
	for part := range strings.SplitSeq(flag, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--%s: %q is not NAME=QUANTITY, such as cpu=500m, or inherit", name, part)
		}
		if k != "cpu" && k != "memory" {
			return nil, fmt.Errorf("--%s: %s cannot be changed; only cpu and memory can", name, k)
		}
		if v == "" {
			delete(values, k)
		} else {
			values[k] = v
		}
	}
	return &api.ProjectResourceMapChange{Values: values}, nil
}

type resourceValueOutput struct {
	Value    string `json:"value"`
	Source   string `json:"source"`
	Template string `json:"template,omitempty"`
}

type resourceMapOutput struct {
	Inherited    bool                           `json:"inherited"`
	Project      map[string]string              `json:"project,omitempty"`
	Installation map[string]string              `json:"installation,omitempty"`
	Effective    map[string]resourceValueOutput `json:"effective,omitempty"`
	Running      map[string]string              `json:"running,omitempty"`
	ClusterSet   []string                       `json:"cluster_set,omitempty"`
}

func resourceMapOf(v *api.ProjectResourceMap) resourceMapOutput {
	out := resourceMapOutput{Inherited: v.GetInherited(), Project: v.GetProject(), Installation: v.GetInstallation(), Running: v.GetRunning(), ClusterSet: v.GetClusterSet(), Effective: map[string]resourceValueOutput{}}
	for name, value := range v.GetEffective() {
		out.Effective[name] = resourceValueOutput{Value: value.Value, Source: strings.ToLower(strings.TrimPrefix(value.Source.String(), "PROJECT_RESOURCE_SOURCE_")), Template: value.Template}
	}
	return out
}

// resourceStates say what a state means and what a person can do about it.
var resourceStates = map[string]string{
	"in_step":            "The pod has these.",
	"no_pod":             "There is no pod now; the next one gets these.",
	"differs":            "The pod has other values. It may be possible to give it these without a restart: --apply in-place.",
	"in_progress":        "The pod asks for these and its node has not given them yet. Look again in a moment.",
	"waiting_for_room":   "The pod asks for these, and its node has no room for them now. The node gives them once there is room. Ask for less, or let a new pod look for another node, where its volume allows that: --apply when-idle.",
	"impossible_on_node": "The pod's node is not able to give these. Ask for less, or let a new pod look for another node, where its volume allows that: --apply when-idle.",
	"refused":            "The cluster does not allow these, for a new pod neither. Ask for less, or have the namespace's quota, limit range or policy changed.",
	"no_permission":      "cxz may not resize pods: its Role is from an older manifest. Apply the installation's manifests again, or replace the pod: --apply when-idle.",
	"cluster_too_old":    "This cluster cannot change a pod that runs, which takes Kubernetes 1.33 or later. Replace the pod: --apply when-idle.",
	"below_use":          "The project uses more memory than the new limit, so its node keeps the old one and tries again. Stop what uses it, raise the limit, or replace the pod: --apply when-idle.",
	"needs_new_pod":      "The pod cannot get these while it runs. Replace it: --apply when-idle, or --apply now to interrupt its sessions.",
}

func writeProjectResources(c *xli.Command, v *api.ProjectResources) error {
	state := strings.ToLower(strings.TrimPrefix(v.State.String(), "PROJECT_RESOURCES_STATE_"))
	says := resourceStates[state]
	if says == "" {
		state, says = "unknown", "Whether the pod has these could not be told."
	}
	apply := "none"
	switch v.Apply {
	case api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE:
		apply = "in_place"
	case api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE:
		apply = "when_idle"
		says = strings.TrimSuffix(says, " Replace it: --apply when-idle, or --apply now to interrupt its sessions.")
	}
	requests, limits := resourceMapOf(v.Requests), resourceMapOf(v.Limits)
	if outputFormat(c) == "json" {
		b, err := json.Marshal(struct {
			State    string            `json:"state"`
			Detail   string            `json:"detail,omitempty"`
			Apply    string            `json:"apply"`
			Problem  string            `json:"problem,omitempty"`
			Requests resourceMapOutput `json:"requests"`
			Limits   resourceMapOutput `json:"limits"`
		}{state, v.Detail, apply, v.Problem, requests, limits})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(c.Writer, string(b))
		return err
	}
	rows := [][]string{}
	for _, list := range []struct {
		name string
		resourceMapOutput
	}{{"requests", requests}, {"limits", limits}} {
		names := map[string]bool{"cpu": true, "memory": true}
		for _, m := range []map[string]string{list.Project, list.Installation, list.Running} {
			for name := range m {
				names[name] = true
			}
		}
		for name := range list.Effective {
			names[name] = true
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			own := orDash(list.Project[name])
			if list.Inherited {
				own = "inherited"
			}
			next := list.Effective[name]
			from := map[string]string{"pod_template": next.Template, "limit": "the limit"}[next.Source]
			if from == "" {
				from = next.Source
			}
			running := orDash(list.Running[name])
			if slices.Contains(list.ClusterSet, name) {
				running += " (LimitRange)"
			}
			rows = append(rows, []string{list.name + "." + name, own, orDash(list.Installation[name]), orDash(next.Value), orDash(from), running})
		}
	}
	if err := writeTable(c.Writer, []string{"resource", "project", "installation", "next pod", "from", "running"}, rows); err != nil {
		return err
	}
	if v.Detail != "" {
		says += "\nReason: " + v.Detail
	}
	switch {
	case apply == "when_idle" && state == "refused":
		says += "\ncxz tries again from time to time. It does not replace the pod, since a new one would be refused as well. --apply cancel stops this."
	case apply == "when_idle":
		says += "\ncxz replaces the pod once the project is idle, unless it gets these before. --apply cancel stops this."
	case apply == "in_place" && (state == "differs" || state == "refused" || state == "no_permission" || state == "impossible_on_node" || state == "cluster_too_old"):
		says += "\ncxz tries again from time to time; --apply in-place tries now."
	}
	if v.Problem != "" {
		says += "\nProblem: " + v.Problem
	}
	_, err := fmt.Fprintln(c.Writer, says)
	return err
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
