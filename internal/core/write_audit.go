// A journal line names no account, so a send is paired with the line at its instant (visum#932).
// Unpaired lines stay in the owner's audit and are not counted here.

package core

import (
	"slices"
	"time"
)

type AuditSend struct {
	At      string // UTC ISO, as stored
	InReach bool
}

const auditSlack = time.Minute

// Sends of the reach are paired first, the same instant before a near one, so a trace another
// send could claim never raises an alert here.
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
