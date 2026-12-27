package main

import (
	"context"
	"fmt"

	"github.com/lesomnus/xli"
)

func administerHub(context.Context, *xli.Command) (hubAdmin, error) {
	return nil, fmt.Errorf("no hub runs on Windows; run this on the hub's host, or start updates of your own nodes in the hub's settings")
}

func administeredHere(context.Context, string) (hubAdmin, string, bool) { return nil, "", false }
