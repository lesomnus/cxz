//go:build !windows

package main

import (
	"context"
	"net/http"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/telemetrystack"
)

// hostTopics is what a web gateway may ask of this host, by topic.
func hostTopics(root string) hostadmin.Topics {
	return hostadmin.Topics{
		"share": hostadmin.Share{Root: root, Publish: func(ctx context.Context, bundle filemap.Bundle) error {
			_, err := publishFileMappings(ctx, root, bundle)
			return err
		}},
		"gateway": hostGateway{root: root, status: installer.WebStatus},
		"relay":   hostRelay{root: root, look: installer.LookAtRelay, start: installer.StartRelay, stop: installer.StopRelay},
		"install": hostadmin.Read(func(r *http.Request) (installScope, error) {
			return readInstallScope(r.Context(), root, hostProjects)
		}),
		"git": hostGit{root: root, projects: hostProjects, publish: installer.PublishGitConfig},
		"engine": hostadmin.Engine{
			Root:    root,
			Publish: func(ctx context.Context, op string) error { _, err := publishDocker(ctx, root, op); return err },
			Running: func(ctx context.Context) (bool, error) { return engineRuns(ctx, root) },
		},
		"updates":          hostUpdates{root: root, command: serverUpdateCommand, attached: attachedHub},
		"telemetry":        hostTelemetry{root: root, look: telemetrystack.LookAt},
		"audit":            hostadmin.Read(func(*http.Request) (auditDocument, error) { return readAudit(root, 50) }),
		configeditor.Topic: hostConfigurationEditor(root).Host(),
	}
}

func engineRuns(ctx context.Context, root string) (bool, error) {
	conn, err := server.Dial(root)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	v, err := resourceclient.New(conn).GetEngineInfo(ctx, &api.Empty{})
	return v.GetState() == "running", err
}
