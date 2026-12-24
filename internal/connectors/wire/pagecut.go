package wire

import (
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// from is "" when unknown, floor is "" when there is none; the gap is nil when nothing was skipped,
// and the warning is "" when there is nothing to tell.
func PageCut(channel, from, floor string, answered []string) (*core.CollectionGap, string) {
	if len(answered) == 0 {
		return nil, ""
	}
	if answered[0] < answered[len(answered)-1] {
		return nil, "backlog longer than the page limit, the next pass reads on"
	}
	oldest := slices.Min(answered)
	if floor != "" && oldest <= floor {
		return nil, ""
	}
	return &core.CollectionGap{Channel: channel, From: from, To: oldest, Reason: core.GapPageLimit},
		"older messages were cut after the page limit"
}
