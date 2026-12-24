// The write audit of a key with a reach. Pure.

package core

import (
	"testing"
	"time"
)

func TestReachWriteAudit(t *testing.T) {
	at := func(second int) time.Time { return time.Date(2026, 3, 1, 9, 0, second, 0, time.UTC) }
	mine := func(second int) AuditSend { return AuditSend{At: ToUTCISO(at(second)), InReach: true} }
	other := func(second int) AuditSend { return AuditSend{At: ToUTCISO(at(second))} }
	for _, one := range []struct {
		name          string
		lines         []time.Time
		sends         []AuditSend
		traced, total int64
	}{
		{"one send each side, both traced", []time.Time{at(0), at(30)}, []AuditSend{mine(0), other(30)}, 1, 1},
		{"a trace missing in the reach", []time.Time{at(0)}, []AuditSend{other(0), mine(500)}, 0, 1},
		{"the line of another send is not mine", []time.Time{at(0)}, []AuditSend{other(0)}, 0, 0},
		{"a line without any send is the owner's to see", []time.Time{at(0), at(200)}, []AuditSend{mine(0)}, 1, 1},
		{"two sends at one instant, one line", []time.Time{at(0)}, []AuditSend{other(0), mine(0)}, 1, 1},
		{"a line a little late", []time.Time{at(20)}, []AuditSend{mine(0)}, 1, 1},
	} {
		traced, total := ReachWriteAudit(one.lines, one.sends)
		if traced != one.traced || total != one.total {
			t.Errorf("%s: %d traced of %d, want %d of %d", one.name, traced, total, one.traced, one.total)
		}
	}
}
