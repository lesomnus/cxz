//go:build !windows

package main

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
)

// hostTopics is what a web gateway may ask of this host, by topic.
func hostTopics(root string) hostadmin.Topics {
	return hostadmin.Topics{
		"engine": hostadmin.Engine{
			Root:    root,
			Publish: func(ctx context.Context, op string) error { _, err := publishDocker(ctx, root, op); return err },
			Running: func(ctx context.Context) (bool, error) { return engineRuns(ctx, root) },
		},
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
