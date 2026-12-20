// Request and retry statistics for the Gmail connector (ported from `statistiques` of
// `assistant/connecteurs/gmail/api.py`).

package gmail

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorStatistics = (*Connector)(nil)

type callStats struct {
	mu       sync.Mutex
	statuses []int
	counts   map[int]int64
	waited   time.Duration
}

func (s *callStats) answered(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.counts == nil {
		s.counts = map[int]int64{}
	}
	if s.counts[status] == 0 {
		s.statuses = append(s.statuses, status)
	}
	s.counts[status]++
}

func (s *callStats) retracted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.counts[http.StatusUnauthorized] == 0 {
		return
	}
	s.counts[http.StatusUnauthorized]--
	if s.counts[http.StatusUnauthorized] == 0 {
		s.statuses = slices.DeleteFunc(s.statuses, func(status int) bool { return status == http.StatusUnauthorized })
	}
}

func (s *callStats) counting(wait func(context.Context, time.Duration) error) func(context.Context, time.Duration) error {
	return func(ctx context.Context, pause time.Duration) error {
		s.mu.Lock()
		s.waited += pause
		s.mu.Unlock()
		return wait(ctx, pause)
	}
}

func (s *callStats) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses, s.counts, s.waited = nil, nil, 0
}

// ResetStatistics starts a new count.
func (c *Connector) ResetStatistics() {
	c.api.stats.reset()
	c.api.throttle.forget()
}

// Statistics reports the HTTP counts and backoff waits since the last reset, using the keys shared with Python.
func (c *Connector) Statistics() core.OrderedObject {
	longest := 0.0
	if wait := c.api.throttle.wait(); wait != nil {
		longest = *wait
	}
	s := c.api.stats
	s.mu.Lock()
	defer s.mu.Unlock()
	byStatus, calls := core.NewOrderedObject(), int64(0)
	for _, status := range s.statuses {
		byStatus.Set(strconv.Itoa(status), core.IntValue(s.counts[status]))
		calls += s.counts[status]
	}
	return core.NewOrderedObject(
		core.Field{Key: "appels", Value: core.IntValue(calls)}, //nolint:misspell // key shared with Python
		core.Field{Key: "par_statut", Value: core.ObjectValue(byStatus)},
		core.Field{Key: "http_429", Value: core.IntValue(s.counts[http.StatusTooManyRequests])},
		core.Field{Key: "retry_after_max_s", Value: core.FloatValue(longest)},
		core.Field{Key: "attente_s", Value: core.FloatValue(math.Round(s.waited.Seconds()*10) / 10)}, //nolint:misspell // key shared with Python
	)
}
