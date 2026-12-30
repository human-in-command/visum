package ipc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Requests run concurrently. ctx is the server's: a client that disconnects does not cancel it, so a write under way is not cut in half.
type Runner func(ctx context.Context, req Request, stdout, stderr io.Writer) int

const (
	requestTimeout = 30 * time.Second
	// A client that stopped reading cannot hold up a stopping server beyond this.
	shutdownGrace = 10 * time.Second
	panicExit     = 1
)

var (
	maxConcurrentRequests = 32
	writeFrameTimeout     = 30 * time.Second
)

var errResponseClosed = errors.New("ipc: the response is already closed")

// It closes l. Any other failure to accept is returned.
func Serve(ctx context.Context, l net.Listener, run Runner) error {
	var running sync.WaitGroup
	defer running.Wait()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	slots := make(chan struct{}, maxConcurrentRequests)
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			_ = l.Close()
			return fmt.Errorf("ipc: accept: %w", err)
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			_ = conn.Close()
			return nil
		}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { <-slots }()
			serveConn(ctx, conn, run)
		}()
	}
}

func serveConn(ctx context.Context, conn net.Conn, run Runner) {
	defer func() { _ = conn.Close() }()
	// The read deadline is set before the cancel hook, which must be able to override it.
	if err := conn.SetReadDeadline(time.Now().Add(requestTimeout)); err != nil {
		return
	}
	response := &response{ctx: ctx, conn: conn}
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetReadDeadline(time.Now())
		response.hasten()
	})
	defer stop()

	req, err := readRequest(conn)
	if err != nil {
		response.refuse(err)
		return
	}
	req.Peer = peerOf(conn)
	code := runRequest(ctx, run, req, response.stream(FrameStdout), response.stream(FrameStderr))
	response.finish(code)
}

func readRequest(r io.Reader) (Request, error) {
	frame, err := DecodeFrame(r)
	if err != nil {
		return Request{}, err
	}
	if frame.Type != FrameRequest {
		return Request{}, fmt.Errorf("%w: type %d where a request was expected", ErrBadFrame, frame.Type)
	}
	return DecodeRequest(frame.Payload)
}

// A panic answers exit 1, and its value is not sent: it may hold data the client may not read.
func runRequest(ctx context.Context, run Runner, req Request, stdout, stderr io.Writer) (code int) {
	defer func() {
		if recover() != nil {
			_, _ = io.WriteString(stderr, "visum: internal error in the server\n")
			code = panicExit
		}
	}()
	return run(ctx, req, stdout, stderr)
}

// Nothing follows the last frame of an answer.
type response struct {
	mu     sync.Mutex
	ctx    context.Context
	conn   deadlineWriter
	closed bool

	deadlineMu sync.Mutex
	deadline   time.Time
	stopBy     time.Time
}

type deadlineWriter interface {
	io.Writer
	SetWriteDeadline(time.Time) error
}

func (r *response) arm() error {
	r.deadlineMu.Lock()
	defer r.deadlineMu.Unlock()
	r.deadline = time.Now().Add(writeFrameTimeout)
	if r.ctx.Err() != nil {
		r.deadline = earlier(r.deadline, r.stopLimit())
	}
	return r.conn.SetWriteDeadline(r.deadline)
}

func (r *response) hasten() {
	r.deadlineMu.Lock()
	defer r.deadlineMu.Unlock()
	if r.deadline.IsZero() {
		r.deadline = r.stopLimit()
	} else {
		r.deadline = earlier(r.deadline, r.stopLimit())
	}
	_ = r.conn.SetWriteDeadline(r.deadline)
}

func (r *response) stopLimit() time.Time {
	if r.stopBy.IsZero() {
		r.stopBy = time.Now().Add(shutdownGrace)
	}
	return r.stopBy
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (r *response) send(f Frame, last bool) error {
	data, err := EncodeFrame(f)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errResponseClosed
	}
	if err = r.arm(); err == nil {
		_, err = r.conn.Write(data)
	}
	// A failed write may leave half a frame on the wire: nothing more can be sent after it.
	r.closed = last || err != nil
	return err
}

// A client that is gone cannot be told: the error is dropped.
func (r *response) finish(code int) {
	_ = r.send(Frame{Type: FrameExit, Payload: EncodeExit(code)}, true)
}

func (r *response) refuse(reason error) {
	message := []byte(reason.Error())
	if len(message) > MaxOutputFrame {
		message = message[:MaxOutputFrame]
	}
	_ = r.send(Frame{Type: FrameError, Payload: message}, true)
}

func (r *response) stream(kind FrameType) io.Writer {
	return streamWriter{response: r, kind: kind}
}

type streamWriter struct {
	response *response
	kind     FrameType
}

func (w streamWriter) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		chunk := p[written:min(len(p), written+MaxOutputFrame)]
		if err := w.response.send(Frame{Type: w.kind, Payload: chunk}, false); err != nil {
			return written, err
		}
		written += len(chunk)
	}
	return written, nil
}
