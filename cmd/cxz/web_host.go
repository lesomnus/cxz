//go:build !windows

package main

import (
	"github.com/lesomnus/cxz/internal/hostadmin"
)

// hostTopics is what a web gateway may ask of this host, by topic.
func hostTopics(root string) hostadmin.Topics {
	return hostadmin.Topics{
		"updates": hostUpdates{root: root, command: serverUpdateCommand},
	}
}
