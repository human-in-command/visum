// What the connector counts during a pass (ported from `statistiques` of `assistant/connecteurs/m365/graph.py`): the
// answers of Graph by status, and the waits. `collect` reports them, and backs off after a 429.

package m365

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

// callStats counts since the last reset.
type callStats struct {
	mu       sync.Mutex
	statuses []int // in the order they were first seen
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

// retracted takes back the refusal of a token that is then renewed: the call is the one sent after it.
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

// counting waits as wait does, and counts the pause.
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
	c.graph.stats.reset()
	c.graph.throttle.forget()
}

// Statistics is the count since the last reset, under the keys of Python.
func (c *Connector) Statistics() core.OrderedObject {
	longest := 0.0
	if wait := c.graph.throttle.wait(); wait != nil {
		longest = *wait
	}
	s := c.graph.stats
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
		core.Field{Key: "attente_s", Value: core.FloatValue(math.Round(s.waited.Seconds()*10) / 10)}) //nolint:misspell // key shared with Python
}
