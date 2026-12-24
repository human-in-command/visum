package imap

import (
	"sync/atomic"

	"github.com/human-in-command/visum/internal/core"
)

type callStats struct {
	imap atomic.Int64
	smtp atomic.Int64
}

func (s *callStats) countIMAP() {
	if s != nil {
		s.imap.Add(1)
	}
}

func (s *callStats) countSMTP() {
	if s != nil {
		s.smtp.Add(1)
	}
}

var _ core.ConnectorStatistics = (*Adapter)(nil)

func (a *Adapter) ResetStatistics() {
	if a.opts.stats != nil {
		a.opts.stats.imap.Store(0)
		a.opts.stats.smtp.Store(0)
	}
}

func (a *Adapter) Statistics() core.OrderedObject {
	var imapCount, smtpCount int64
	if a.opts.stats != nil {
		imapCount, smtpCount = a.opts.stats.imap.Load(), a.opts.stats.smtp.Load()
	}
	return core.NewOrderedObject(
		core.Field{Key: "imap", Value: core.IntValue(imapCount)},
		core.Field{Key: "smtp", Value: core.IntValue(smtpCount)})
}
