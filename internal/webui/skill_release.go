package webui

import (
	"context"
	"log"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/resource"
)

// releaseSkills makes the skills a hub brought this installation's own. The
// node does it, and not the hub that removes it, so that one which was away then
// does it too, when it next dials. A hub that knows the node after all marks them
// again the next time it compares them; see [settling.settle].
//
// It reports whether there is nothing left to do.
func releaseSkills(ctx context.Context, skills resource.SkillServiceClient) bool {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, err := skills.List(ctx, resource.SkillListRequest_builder{Size: 500}.Build())
	if status.Code(err) == codes.Unimplemented {
		return true
	}
	if err != nil {
		log.Printf("cxz web: skills of the hub that does not know this gateway: %v", err)
		return false
	}
	done := true
	for _, v := range list.GetItems() {
		if !v.GetHub() {
			continue
		}
		_, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: skillNamed(v.GetName()), Hub: proto.Bool(false), DateUpdated: v.GetDateUpdated()}.Build())
		if err != nil {
			log.Printf("cxz web: skill %s is still marked as a hub's: %v", v.GetName(), err)
			done = false
		}
	}
	return done
}
