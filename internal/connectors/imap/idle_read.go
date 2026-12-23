// The reader of the IMAP connection: the network delay runs while nothing arrives. A large mail on a slow link comes
// in many reads, each with the whole delay.

package imap

import (
	"io"
	"time"
)

// deadlineSource is a connection as the reader uses it.
type deadlineSource interface {
	io.Reader
	SetReadDeadline(at time.Time) error
}

type idleReader struct {
	source deadlineSource
	delay  func() time.Duration // asked at each read: logout shortens it
}

func (r *idleReader) Read(p []byte) (int, error) {
	if delay := r.delay(); delay > 0 {
		_ = r.source.SetReadDeadline(time.Now().Add(delay))
	}
	return r.source.Read(p)
}
