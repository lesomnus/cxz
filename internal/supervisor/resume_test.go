package supervisor

import "github.com/lesomnus/cxz/internal/core"

func resumed(events []core.Event) resume {
	r := resume{Snapshot: Replay(nil)}
	for _, e := range events {
		r.add(e)
	}
	return r
}

func resumeEvents(events []core.Event) []core.Event { return resumed(events).events }

func makeHistoryCheckpoint(events []core.Event, most int) (core.Event, error) {
	r := resumed(events)
	return r.checkpoint(events[len(events)-1], most)
}
