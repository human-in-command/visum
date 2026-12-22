// What a read stopped at its page bound left behind, for the connectors that page a list of messages: a gap when the
// source answered newest first, only a warning when it answered oldest first and the next pass reads on. Pure.

package wire

import (
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

// PageCut tells what a cut read left behind. answered holds the instants of the messages read, in the order the source
// answered them. from is the cursor before the pass, "" when unknown: the start of the gap. floor is the instant
// before which the pass keeps nothing, "" when there is none. It answers the gap of channel, or nil when nothing was
// skipped, and the warning to tell after the name of the source, "" when there is nothing to tell.
func PageCut(channel, from, floor string, answered []string) (*core.CollectionGap, string) {
	if len(answered) == 0 {
		return nil, ""
	}
	if answered[0] < answered[len(answered)-1] {
		return nil, "backlog longer than the page limit, the next pass reads on"
	}
	oldest := slices.Min(answered)
	if floor != "" && oldest <= floor {
		return nil, "" // the pages reached what was already read
	}
	return &core.CollectionGap{Channel: channel, From: from, To: oldest, Reason: core.GapPageLimit},
		"older messages were cut after the page limit"
}
