//go:build !windows

package main

import (
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/installer"
)

// hostTopics is what a web gateway may ask of this host, by topic.
func hostTopics(root string) hostadmin.Topics {
	return hostadmin.Topics{
		"relay": hostRelay{root: root, look: installer.LookAtRelay, start: installer.StartRelay, stop: installer.StopRelay},
	}
}
