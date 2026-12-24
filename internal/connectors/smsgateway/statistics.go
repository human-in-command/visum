package smsgateway

import (
	"sync/atomic"

	"github.com/human-in-command/visum/internal/core"
)

type callStats struct {
	requests atomic.Int64
	sends    atomic.Int64
}

func (s *callStats) countRequest() {
	if s != nil {
		s.requests.Add(1)
	}
}

func (s *callStats) countSend() {
	if s != nil {
		s.sends.Add(1)
	}
}

var _ core.ConnectorStatistics = (*Connector)(nil)

func (c *Connector) ResetStatistics() {
	if c.stats != nil {
		c.stats.requests.Store(0)
		c.stats.sends.Store(0)
	}
}

func (c *Connector) Statistics() core.OrderedObject {
	var requests, sends int64
	if c.stats != nil {
		requests, sends = c.stats.requests.Load(), c.stats.sends.Load()
	}
	return core.NewOrderedObject( //nolint:misspell // keys shared with Python
		core.Field{Key: "requetes", Value: core.IntValue(requests)}, //nolint:misspell // key shared with Python
		core.Field{Key: "envois", Value: core.IntValue(sends)})      //nolint:misspell // key shared with Python
}
