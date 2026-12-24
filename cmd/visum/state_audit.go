// The write audit of `state`: the journal against the sends of the database, over the reach of the caller.

package main

import (
	"context"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// writeAudit counts the journal lines and the real sends since an instant. A key with a reach is told of its own sends
// alone (visum#932): the two counts are cut to them, so another agent's send raises no alert and is not revealed.
func writeAudit(ctx context.Context, native nativeRead, since string) (journal, sends int64, err error) {
	lines := writesLogLines(native)
	if native.db.Reach() == nil {
		if sends, err = native.db.SendsSince(ctx, since); err != nil {
			return 0, 0, err
		}
		journal, _ = compareJournal(lines, sends, since)
		return journal, sends, nil
	}
	all, err := native.db.SendsOfReachSince(ctx, since)
	if err != nil {
		return 0, 0, err
	}
	instants := []time.Time{}
	for _, line := range lines {
		if at, ok := journalSendInstant(line); ok {
			instants = append(instants, at)
		}
	}
	journal, sends = core.ReachWriteAudit(instants, all)
	return journal, sends, nil
}
