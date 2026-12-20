// The time bound of a request. Like the socket timeout of the Python client, it bounds a silence and not the whole
// exchange: a large attachment that keeps arriving is not cut, a server that stops answering is. A second bound, on the
// whole exchange, stops a server that answers one byte at a time.

package connectors

import (
	"context"
	"errors"
	"io"
	"time"
)

// exchangeLimit bounds a whole exchange, whatever its progress.
const exchangeLimit = 10 * time.Minute

// errStalled ends an exchange that stopped moving.
var errStalled = errors.New("no progress within the time limit")

// stallGuard cancels a context when nothing moved for limit.
type stallGuard struct {
	limit time.Duration
	timer *time.Timer
}

// guardStall is a context canceled after limit without a call to progress, and the function that releases it.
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

// watch is a reader whose every read that gives bytes counts as progress.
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
