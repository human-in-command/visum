// The store drops by reference what it already holds.

package wire

import (
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// Three days cover a phone left off over a weekend; a later message is not collected.
const LateOverlap = 72 * time.Hour

// The past that the first pass left aside stays aside.
// Without a floor yet, the cursor itself.
func ReadFrom(cursor, floor string) string {
	at, err := core.ParseUTC(cursor)
	if err != nil || floor == "" || floor >= cursor {
		return cursor
	}
	return max(core.ToUTCISO(at.Add(-LateOverlap)), floor)
}

// Only these conversations are read again, never every one each pass.
const (
	activeWindow = 24 * time.Hour
	activeReread = time.Hour
	quietReread  = 24 * time.Hour
)

// A message stamped before the last one moves nothing in that answer.
func RereadDue(now, last, rereadAt string) bool {
	at, err := core.ParseUTC(now)
	if err != nil || last == "" || last < core.ToUTCISO(at.Add(-LateOverlap)) {
		return false
	}
	every := quietReread
	if last >= core.ToUTCISO(at.Add(-activeWindow)) {
		every = activeReread
	}
	return rereadAt == "" || rereadAt <= core.ToUTCISO(at.Add(-every))
}

// Never drops one just read: a larger window would come back as new at every pass.
func TrimSeen(seen, read []string, maxSeen int) []string {
	excess := len(seen) - maxSeen
	if excess <= 0 {
		return seen
	}
	kept := make([]string, 0, max(maxSeen, len(read)))
	for _, ref := range seen {
		if excess > 0 && !slices.Contains(read, ref) {
			excess--
			continue
		}
		kept = append(kept, ref)
	}
	return kept
}
