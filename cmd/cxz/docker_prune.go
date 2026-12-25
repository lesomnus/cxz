//go:build !windows

package main

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
)

func dockerPruneCommand() *xli.Command {
	return &xli.Command{
		Name: "prune", Brief: "Remove unused build cache; images, containers and volumes stay",
		Flags:   flg.Flags{switchFlag("yes", "Confirm removal; without it only the size is shown"), formatFlag()},
		Handler: withConnection(dockerPrune),
	}
}

func dockerPrune(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	info, err := client.GetEngineInfo(ctx, &api.Empty{})
	if err != nil {
		return err
	}
	if info.State != "running" {
		return fmt.Errorf("the shared Docker engine is not running (%s); start it with cxz docker up", cmp.Or(info.State, info.Mode, "unknown"))
	}
	size, reclaimable := cmp.Or(info.BuildCache, "unknown"), cmp.Or(info.Reclaimable, "unknown")
	fmt.Fprintf(c.ErrWriter, "Build cache: %s, reclaimable %s\n", tableCell(size), tableCell(reclaimable))
	if info.UsageError != "" {
		fmt.Fprintln(c.ErrWriter, "Its size could not be read:", plainText(info.UsageError))
	}
	if !flg.MustGet[bool](c, "yes") {
		return fmt.Errorf("docker prune removes all unused build cache, so the next builds are slower; pass --yes to confirm")
	}
	out, err := client.PruneEngine(ctx, &api.Empty{})
	if err != nil {
		return err
	}
	if outputFormat(c) == "json" {
		return writeJSON(c.Writer, map[string]string{"build_cache": info.BuildCache, "reclaimable": info.Reclaimable, "status": out.Status})
	}
	_, err = fmt.Fprintln(c.Writer, cmp.Or(plainText(out.Status), "Build cache removed"))
	return err
}
