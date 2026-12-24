// The time bound is a silence bound: a large upload that keeps arriving is not cut.
// A second bound on the whole exchange stops a server that answers one byte at a time.

package connectors

import (
	"context"
	"errors"
	"io"
	"time"
)

const exchangeLimit = 10 * time.Minute

var errStalled = errors.New("no progress within the time limit")

type stallGuard struct {
	limit time.Duration
	timer *time.Timer
}

func guardStall(parent context.Context, limit time.Duration) (context.Context, *stallGuard, func()) {
	bounded, release := context.WithTimeoutCause(parent, exchangeLimit, errStalled)
	ctx, cancel := context.WithCancelCause(bounded)
	guard := &stallGuard{limit: limit, timer: time.AfterFunc(limit, func() { cancel(errStalled) })}
	return ctx, guard, func() {
		guard.timer.Stop()
		cancel(nil)
		release()
	}
}

func (g *stallGuard) watch(reader io.Reader) io.Reader {
	return &watchedReader{reader: reader, guard: g}
}

type watchedReader struct {
	reader io.Reader
	guard  *stallGuard
}

func (w *watchedReader) Read(buffer []byte) (int, error) {
	n, err := w.reader.Read(buffer)
	// A timer that already fired stays fired: the exchange it canceled does not come back.
	if n > 0 && w.guard.timer.Stop() {
		w.guard.timer.Reset(w.guard.limit)
	}
	return n, err
}
