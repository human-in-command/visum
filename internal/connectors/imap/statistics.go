// What an IMAP/SMTP adapter counts during a pass: the connections it opened (`statistiques` of the Python connector),
// which `collect` reports under `stats_connecteur`.
package imap

import (
	"sync/atomic"

	"github.com/human-in-command/visum/internal/core"
)

// callStats counts the connections opened since the last reset.
type callStats struct {
	imap atomic.Int64
	smtp atomic.Int64
}

// countIMAP counts one IMAP connection; an adapter built without counters counts nothing.
func (s *callStats) countIMAP() {
	if s != nil {
		s.imap.Add(1)
	}
}

// countSMTP counts one SMTP connection.
func (s *callStats) countSMTP() {
	if s != nil {
		s.smtp.Add(1)
	}
}

var _ core.ConnectorStatistics = (*Adapter)(nil)

// ResetStatistics starts a new count (`reinitialiser_statistiques`).
func (a *Adapter) ResetStatistics() {
	if a.opts.stats != nil {
		a.opts.stats.imap.Store(0)
		a.opts.stats.smtp.Store(0)
	}
}

// Statistics is the count of connections opened: `imap` and `smtp` (`statistiques`).
func (a *Adapter) Statistics() core.OrderedObject {
	var imapCount, smtpCount int64
	if a.opts.stats != nil {
		imapCount, smtpCount = a.opts.stats.imap.Load(), a.opts.stats.smtp.Load()
	}
	return core.NewOrderedObject(
		core.Field{Key: "imap", Value: core.IntValue(imapCount)},
		core.Field{Key: "smtp", Value: core.IntValue(smtpCount)})
}
