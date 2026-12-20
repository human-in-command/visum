// What the SMS Gateway adapter counts during a pass: the requests it made and the messages it sent (`statistiques` of
// the Python connector), which `collect` reports under `stats_connecteur`.
package smsgateway

import (
	"sync/atomic"

	"github.com/human-in-command/visum/internal/core"
)

// callStats counts the requests and the sends since the last reset.
type callStats struct {
	requests atomic.Int64
	sends    atomic.Int64
}

// countRequest counts one request; a connector built without counters counts nothing.
func (s *callStats) countRequest() {
	if s != nil {
		s.requests.Add(1)
	}
}

// countSend counts one message sent.
func (s *callStats) countSend() {
	if s != nil {
		s.sends.Add(1)
	}
}

var _ core.ConnectorStatistics = (*Connector)(nil)

// ResetStatistics starts a new count (`reinitialiser_statistiques`).
func (c *Connector) ResetStatistics() {
	if c.stats != nil {
		c.stats.requests.Store(0)
		c.stats.sends.Store(0)
	}
}

// Statistics is the count of requests and sends: `requetes` and `envois` (`statistiques`).
func (c *Connector) Statistics() core.OrderedObject {
	var requests, sends int64
	if c.stats != nil {
		requests, sends = c.stats.requests.Load(), c.stats.sends.Load()
	}
	return core.NewOrderedObject( //nolint:misspell // keys shared with Python
		core.Field{Key: "requetes", Value: core.IntValue(requests)}, //nolint:misspell // key shared with Python
		core.Field{Key: "envois", Value: core.IntValue(sends)})      //nolint:misspell // key shared with Python
}
