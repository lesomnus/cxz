//go:build !windows

package main

import (
	"strings"
	"testing"

	"github.com/lesomnus/xli/xlitest"
)

func TestAnAddressBeforeANameIsRefusedAsOne(t *testing.T) {
	for _, args := range [][]string{
		{"session", "new", "hub://cxz.example/box-a::hello"},
		{"project", "stop", "ssh://me@box::hello"},
		{"chat", "hub://cxz.example/box-a::hello"},
		{"session", "stop", "tcp://[::1]:7348::hello"},
	} {
		got := xlitest.Run(t, newRoot(t.TempDir()), args...)
		address := strings.TrimSuffix(args[len(args)-1], "::hello")
		if got.Err == nil || strings.Contains(got.Err.Error(), "not installed") || !strings.Contains(got.Err.Error(), "cxz --endpoint "+address+" ") {
			t.Errorf("%v: %v", args, got.Err)
		}
	}
}
