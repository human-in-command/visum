// The margin a phone inbox is asked again, for a message delivered late: stamped before the newest one already
// collected. The store drops by reference what it already holds. Pure.

package wire

import (
	"slices"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// LateOverlap is how far before its cursor a phone pass asks again. Three days cover a phone left off or out of reach
// over a weekend; a message later than that is not collected.
const LateOverlap = 72 * time.Hour

// ReadFrom is since when a pass reads: LateOverlap before cursor, never before floor, which is where the first pass
// stopped (the past it left aside stays aside). Without a floor yet, the cursor itself.
func ReadFrom(cursor, floor string) string {
	at, err := core.ParseUTC(cursor)
	if err != nil || floor == "" || floor >= cursor {
		return cursor
	}
	return max(core.ToUTCISO(at.Add(-LateOverlap)), floor)
}

// Re-read periods of a conversation the source calls unchanged: one whose last message is within the last 24 hours
// is read again an hour after it was last read, so that a message delivered late in it arrives within the hour; an
// older one (still within LateOverlap) a day after. Only these conversations are read again, never every one each pass.
const (
	activeWindow = 24 * time.Hour
	activeReread = time.Hour
	quietReread  = 24 * time.Hour
)

// RereadDue says that a conversation the source calls unchanged is read anyway: a message stamped before its last one
// moves nothing in that answer. Only one active within LateOverlap is read again, see activeReread and quietReread.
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

// TrimSeen bounds the remembered references to maxSeen, oldest out first, but never drops one just read: a window
// larger than the bound would otherwise come back as new at every pass.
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
