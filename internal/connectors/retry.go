// A write is never sent again: its failure goes up, and the caller decides.

package connectors

import (
	"context"
	"net/http"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// Attempts counts the first one; the zero value never sends one twice.
// A read waits once on a 429, and only when the provider asks for at most MaxRateLimitPause: beyond, the pass steps back.
type RetryPolicy struct {
	Attempts          int
	FirstPause        time.Duration
	MaxPause          time.Duration
	MaxRateLimitPause time.Duration
}

func DefaultReadRetry() RetryPolicy {
	return RetryPolicy{Attempts: 3, FirstPause: 1500 * time.Millisecond, MaxPause: 20 * time.Second,
		MaxRateLimitPause: 10 * time.Second}
}

// pause is how long to wait before another attempt, and whether there is one. attempt counts from one.
func (p RetryPolicy) pause(write bool, failure *core.ConnectorError, attempt int) (time.Duration, bool) {
	if write || attempt >= p.Attempts {
		return 0, false
	}
	pause := min(p.FirstPause<<(attempt-1), p.MaxPause)
	switch failure.Status {
	case http.StatusTooManyRequests:
		if failure.RetryAfter != nil {
			if *failure.RetryAfter > p.MaxRateLimitPause.Seconds() {
				return 0, false
			}
			pause = time.Duration(*failure.RetryAfter * float64(time.Second))
		}
		return pause, attempt == 1 && pause <= p.MaxRateLimitPause
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return pause, true
	}
	return 0, false
}

func sleepFor(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
