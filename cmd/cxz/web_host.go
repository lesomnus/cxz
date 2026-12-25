//go:build !windows

package main

import (
	"net/http"

	"github.com/lesomnus/cxz/internal/hostadmin"
)

// hostTopics is what a web gateway may ask of this host, by topic.
func hostTopics(root string) hostadmin.Topics {
	return hostadmin.Topics{
		"install": hostadmin.Read(func(r *http.Request) (installScope, error) {
			return readInstallScope(r.Context(), root, hostProjects)
		}),
	}
}
