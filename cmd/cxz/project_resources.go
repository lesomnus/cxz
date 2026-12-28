//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

// `resources` shows the CPU and memory of a project on Kubernetes, and with a
// flag changes what its later pods are made with. It never touches the pod.
func projectResourcesCommand() *xli.Command {
	return &xli.Command{Name: "resources", Brief: "Show or change the CPU and memory of a Kubernetes project; a change applies when its pod is next made", Args: arg.Args{projectArg("PROJECT", false)},
		Flags: flg.Flags{
			&flg.String{Name: "requests", Brief: "CPU and memory to reserve, such as cpu=500m,memory=2Gi; one not named keeps its value and cpu= unsets it. inherit uses the installation's"},
			&flg.String{Name: "limits", Brief: "The most CPU and memory it may use, written the same way"},
		},
		Handler: withConnection(func(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
			target := arg.MustGet[string](c, "PROJECT")
			if goesRemote(ctx, c) {
				_, target = multiclient.Split(target)
			}
			requests, hasRequests := flg.Get[string](c, "requests")
			limits, hasLimits := flg.Get[string](c, "limits")
			v, err := client.GetProjectResources(ctx, &api.ProjectResourcesInput{Workspace: target})
			if err != nil {
				return err
			}
			if hasRequests || hasLimits {
				change := &api.ProjectResourcesChange{Workspace: target, ClientId: core.ID()}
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

func writeProjectResources(c *xli.Command, v *api.ProjectResources) error {
	state := strings.ToLower(strings.TrimPrefix(v.State.String(), "PROJECT_RESOURCES_STATE_"))
	says := map[string]string{
		"in_step": "The pod has these.",
		"differs": "The pod keeps what it has until it is made again: when the project is stopped and started, or after it was put to sleep or its runtime replaced.",
		"no_pod":  "There is no pod now; the next one gets these.",
	}[state]
	if says == "" {
		state, says = "unknown", "Whether the pod has these could not be told."
	}
	requests, limits := resourceMapOf(v.Requests), resourceMapOf(v.Limits)
	if outputFormat(c) == "json" {
		b, err := json.Marshal(struct {
			State    string            `json:"state"`
			Problem  string            `json:"problem,omitempty"`
			Requests resourceMapOutput `json:"requests"`
			Limits   resourceMapOutput `json:"limits"`
		}{state, v.Problem, requests, limits})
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
