// The write audit of a key with a reach (visum#932): journal lines and real sends, both cut to the sends of its reach.
// A journal line says nothing of its account, so each send is paired with the line written at its instant. What no
// send pairs with stays in the owner's audit and is not counted here. Pure.

package core

import (
	"slices"
	"time"
)

// AuditSend is one real send of the database, and whether the reach holds it.
type AuditSend struct {
	At      string // UTC ISO, as stored
	InReach bool
}

// auditSlack is how far from its send a journal line may be dated and still be its trace.
const auditSlack = time.Minute

// ReachWriteAudit counts the sends of the reach and, among them, those the journal traces; lines are the instants of
// the journal. The sends of the reach are paired first, at the same instant before a near one, so that a trace another
// send also could claim never raises an alert here.
func ReachWriteAudit(lines []time.Time, sends []AuditSend) (traced, total int64) {
	free := slices.Clone(lines)
	mine := []time.Time{}
	for _, send := range sends {
		if !send.InReach {
			continue
		}
		total++
		if at, err := ParseUTC(send.At); err == nil {
			mine = append(mine, at.Truncate(time.Second))
		}
	}
	for _, slack := range []time.Duration{0, auditSlack} {
		mine = slices.DeleteFunc(mine, func(at time.Time) bool {
			found := slices.IndexFunc(free, func(line time.Time) bool { return line.Sub(at).Abs() <= slack })
			if found < 0 {
				return false
			}
			free = slices.Delete(free, found, found+1)
			traced++
			return true
		})
	}
	return traced, total
}
