//go:build windows

package main

import (
	"context"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/xli"
)

func aiLogin(_ context.Context, _ *xli.Command, _ api.SessionsClient, _ string, r *api.AuxLoginInfoReply) error {
	return fmt.Errorf("an auxiliary AI login is not made from Windows; run cxz ai login %s on Linux, or log in on the web under Settings, Auxiliary AI", r.Account)
}
