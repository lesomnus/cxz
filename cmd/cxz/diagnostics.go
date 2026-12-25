//go:build !windows

package main

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/projectref"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"os"
	"os/exec"
	"time"
)

func doctorCommand() *xli.Command {
	return &xli.Command{Name: "doctor", Brief: "Read-only installation and project health checks", Handler: onRun(func(ctx context.Context, c *xli.Command) error {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		type check struct {
			Name   string `json:"name"`
			OK     bool   `json:"ok"`
			Detail string `json:"detail"`
		}
		checks := []check{}
		healthy := true
		add := func(name string, err error, detail string) {
			if err != nil {
				healthy = false
				detail = err.Error()
			}
			checks = append(checks, check{name, err == nil, detail})
		}
		_, err := settings.Load(stateFrom(ctx))
		add("settings", err, "valid non-secret preferences")
		_, err = dockerx.Run(ctx, "info", "--format", "{{.ServerVersion}}")
		add("docker", err, "engine reachable")
		v, err := transport.Load(stateFrom(ctx))
		add("installation", err, "locator available")
		if err == nil {
			_, err = dockerx.Owned(ctx, v.Container, v.Owner, "")
			add("manager", err, v.Container)
			if err == nil {
				conn, e := transport.Dial(stateFrom(ctx))
				add("transport", e, "Docker exec bridge")
				if e == nil {
					defer conn.Close()
					client := resourceclient.New(conn)
					projects, e := client.Projects(ctx, &api.Empty{})
					add("projects", e, "inventory reconciled")
					if e == nil {
						for _, p := range projects.Projects {
							if p.State == "foreign" {
								continue
							}
							var failure error
							if p.ProvisionState == "failed" || p.ProvisionState == "interrupted" {
								failure = fmt.Errorf("%s at %s: %s; inspect cxz project logs %s", p.ProvisionState, p.ProvisionStep, p.Error, p.Id)
							}
							add("project:"+p.Id, failure, p.State+" / "+p.ProvisionStep)
						}
					}
					_, e = client.List(ctx, &api.Empty{})
					add("sessions", e, "session registry reachable; vendor authentication is not tested")
				}
			}
		}
		if err = writeOutput(c, checks); err != nil {
			return err
		}
		if !healthy {
			return fmt.Errorf("health checks failed; see check details (no credentials were read)")
		}
		return nil
	})}
}

// A project registered before IDs were UUIDs keeps its log under its old ID,
// which a UUID cannot be turned back into. The Manager leaves a link from one to
// the other among the exports; any other project has a directory there, or nothing.
const provisionLogScript = `d=$(readlink "$1/assets/exports/$2") || d=$2; exec tail -n "$3" -- "$1/projects/$d/provision.log"`

func provisionLogCommand(state, id string, lines uint64) ([]string, error) {
	if _, err := uuid.Parse(id); err != nil || projectid.Canonical(id) != id {
		return nil, fmt.Errorf("the Manager reported an invalid project ID %q", id)
	}
	return []string{"sh", "-c", provisionLogScript, "cxz-provision-log", state, id, fmt.Sprint(lines)}, nil
}

func logsCommand() *xli.Command {
	return &xli.Command{Name: "logs", Brief: "Show manager logs or project provisioning logs; may contain private hook output", Args: arg.Args{stringArg("PROJECT", true)}, Flags: flg.Flags{&flg.Uint64{Name: "tail", Default: ptr(uint64(100)), Brief: "Lines, 1–10000"}}, Handler: onRun(func(ctx context.Context, c *xli.Command) error {
		n := flg.MustGet[uint64](c, "tail")
		if n < 1 || n > 10000 {
			return fmt.Errorf("tail must be 1–10000")
		}
		v, err := transport.Load(stateFrom(ctx))
		if err != nil {
			return fmt.Errorf("host installation required: %w", err)
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err = dockerx.Owned(ctx, v.Container, v.Owner, ""); err != nil {
			return err
		}
		args := []string{"logs", "--tail", fmt.Sprint(n), v.Container}
		name, _ := arg.Get[string](c, "PROJECT")
		if name != "" {
			conn, err := transport.Dial(stateFrom(ctx))
			if err != nil {
				return err
			}
			defer conn.Close()
			list, err := resourceclient.New(conn).Projects(ctx, &api.Empty{})
			if err != nil {
				return err
			}
			if st, err := os.Stat(name); err == nil && st.IsDir() {
				if name, err = dockerx.EnginePath(name); err != nil {
					return err
				}
			}
			p, err := projectref.Resolve(list.Projects, name)
			if err != nil {
				return err
			}
			command, err := provisionLogCommand("/var/lib/cxz", p.Id, n)
			if err != nil {
				return err
			}
			args = append([]string{"exec", v.Container}, command...)
		}
		cmd := exec.CommandContext(ctx, "docker", args...)
		// Docker logs uses stderr for the container's stderr. Keep streams intact.
		cmd.Stdout = c.Writer
		cmd.Stderr = c.ErrWriter
		cmd.Env = os.Environ()
		return cmd.Run()
	})}
}
