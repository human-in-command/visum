package ipc

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setBounds(t *testing.T, requests int, frame time.Duration) {
	t.Helper()
	oldRequests, oldFrame := maxConcurrentRequests, writeFrameTimeout
	maxConcurrentRequests, writeFrameTimeout = requests, frame
	t.Cleanup(func() { maxConcurrentRequests, writeFrameTimeout = oldRequests, oldFrame })
}

func TestServeBoundsConcurrentRequests(t *testing.T) {
	setBounds(t, 2, writeFrameTimeout)
	var active, peak atomic.Int32
	entered := make(chan struct{}, 5)
	release := make(chan struct{})
	l, _ := startServer(t, func(context.Context, Request, io.Writer, io.Writer) int {
		now := active.Add(1)
		for {
			seen := peak.Load()
			if now <= seen || peak.CompareAndSwap(seen, now) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		active.Add(-1)
		return 0
	})
	open := sync.OnceFunc(func() { close(release) })
	t.Cleanup(open)

	var clients sync.WaitGroup
	for range 5 {
		clients.Add(1)
		go func() {
			defer clients.Done()
			code, err := forward(context.Background(), l.dial(), Request{}, io.Discard, io.Discard)
			if err != nil || code != 0 {
				t.Errorf("got %d, %v", code, err)
			}
		}()
	}
	<-entered
	<-entered
	select {
	case <-entered:
		t.Error("a third request started while two were running")
	case <-time.After(100 * time.Millisecond):
	}
	open()
	clients.Wait()
	if got := peak.Load(); got != 2 {
		t.Errorf("peak concurrency: %d, want 2", got)
	}
}

func TestStalledReaderFreesItsSlot(t *testing.T) {
	setBounds(t, 1, 100*time.Millisecond)
	ended := make(chan error, 1)
	l, _ := startServer(t, func(_ context.Context, req Request, stdout, _ io.Writer) int {
		if len(req.Args) == 0 {
			return 0
		}
		chunk := make([]byte, MaxOutputFrame)
		for range 64 {
			if _, err := stdout.Write(chunk); err != nil {
				ended <- err
				return 1
			}
		}
		ended <- nil
		return 0
	})

	conn := l.dial()
	t.Cleanup(func() { _ = conn.Close() })
	payload, err := EncodeRequest(Request{Args: []string{"stall"}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := EncodeFrame(Frame{Type: FrameRequest, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(data); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("every write succeeded without a reader")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the write did not time out")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if code, err := forward(ctx, l.dial(), Request{}, io.Discard, io.Discard); err != nil || code != 0 {
		t.Errorf("next request: %d, %v", code, err)
	}
}

type deadlineRecorder struct {
	io.Writer
	last time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(at time.Time) error {
	d.last = at
	return nil
}

func TestWriteDeadlineNeverOutlastsShutdownGrace(t *testing.T) {
	setBounds(t, maxConcurrentRequests, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn := &deadlineRecorder{Writer: io.Discard}
	r := &response{ctx: ctx, conn: conn}
	send := func() {
		t.Helper()
		if err := r.send(Frame{Type: FrameStdout, Payload: []byte("x")}, false); err != nil {
			t.Fatal(err)
		}
	}

	send()
	if left := time.Until(conn.last); left <= shutdownGrace {
		t.Errorf("while serving: %v left, want the frame timeout", left)
	}
	cancel()
	r.hasten()
	limit := conn.last
	if left := time.Until(limit); left > shutdownGrace {
		t.Errorf("on stop: %v left, want at most %v", left, shutdownGrace)
	}
	send()
	if conn.last.After(limit) {
		t.Errorf("a later frame moved the deadline from %v to %v", limit, conn.last)
	}
	writeFrameTimeout = time.Millisecond
	send()
	if !conn.last.Before(limit) {
		t.Errorf("a shorter frame timeout was not applied: %v, limit %v", conn.last, limit)
	}
}
