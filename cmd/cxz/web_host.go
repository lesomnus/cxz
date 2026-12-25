//go:build !windows

package main

import (
	"context"

	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/hostadmin"
)

// hostTopics is what a web gateway may ask of this host, by topic.
func hostTopics(root string) hostadmin.Topics {
	return hostadmin.Topics{
		"share": hostadmin.Share{Root: root, Publish: func(ctx context.Context, bundle filemap.Bundle) error {
			_, err := publishFileMappings(ctx, root, bundle)
			return err
		}},
	}
}
