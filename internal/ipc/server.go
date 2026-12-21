// The server side: accept connections, read one request from each, run it and stream what the Runner writes,
// then its exit code.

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

// Runner runs one request and answers its exit code. It may write to stdout and stderr from several
// goroutines; writing fails once it has returned or once the client is gone. Requests run concurrently. ctx
// is the server's: a client that disconnects does not cancel it, so a write under way is not cut in half.
type Runner func(ctx context.Context, req Request, stdout, stderr io.Writer) int

const (
	// requestTimeout bounds the time a client has to send its whole request.
	requestTimeout = 30 * time.Second
	// shutdownGrace bounds how long a client that stopped reading can hold up a stopping server.
	shutdownGrace = 10 * time.Second
	// panicExit is the exit code of a request whose Runner panicked.
	panicExit = 1
)

var errResponseClosed = errors.New("ipc: the response is already closed")

// Serve answers the connections of l until ctx is cancelled, then stops accepting, waits for the requests
// under way and answers nil. It closes l. Any other failure to accept is returned.
func Serve(ctx context.Context, l net.Listener, run Runner) error {
	var running sync.WaitGroup
	defer running.Wait()
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			_ = l.Close()
			return fmt.Errorf("ipc: accept: %w", err)
		}
		running.Add(1)
		go func() {
			defer running.Done()
			serveConn(ctx, conn, run)
		}()
	}
}

// serveConn answers one connection and closes it.
func serveConn(ctx context.Context, conn net.Conn, run Runner) {
	defer func() { _ = conn.Close() }()
	// The read deadline is set before the cancel hook, which must be able to override it.
	if err := conn.SetReadDeadline(time.Now().Add(requestTimeout)); err != nil {
		return
	}
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetReadDeadline(time.Now())
		_ = conn.SetWriteDeadline(time.Now().Add(shutdownGrace))
	})
	defer stop()

	response := &response{conn: conn}
	req, err := readRequest(conn)
	if err != nil {
		response.refuse(err)
		return
	}
	req.Peer = peerOf(conn)
	code := runRequest(ctx, run, req, response.stream(FrameStdout), response.stream(FrameStderr))
	response.finish(code)
}

// readRequest reads the single request frame of a connection.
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

// runRequest runs the Runner, turning its panic into exit 1. The panic value is not sent: it may hold data
// the client has no right to read.
func runRequest(ctx context.Context, run Runner, req Request, stdout, stderr io.Writer) (code int) {
	defer func() {
		if recover() != nil {
			_, _ = io.WriteString(stderr, "visum: internal error in the server\n")
			code = panicExit
		}
	}()
	return run(ctx, req, stdout, stderr)
}

// response serializes the frames of one answer: nothing follows its last frame.
type response struct {
	mu     sync.Mutex
	conn   io.Writer
	closed bool
}

// send writes one frame; last closes the response behind it.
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
	_, err = r.conn.Write(data)
	// A failed write may leave half a frame on the wire: nothing more can be sent after it.
	r.closed = last || err != nil
	return err
}

// finish sends the exit code. A client that is gone cannot be told anything, so the error is dropped.
func (r *response) finish(code int) {
	_ = r.send(Frame{Type: FrameExit, Payload: EncodeExit(code)}, true)
}

// refuse tells the client why its request was not run, as far as it still listens.
func (r *response) refuse(reason error) {
	message := []byte(reason.Error())
	if len(message) > MaxOutputFrame {
		message = message[:MaxOutputFrame]
	}
	_ = r.send(Frame{Type: FrameError, Payload: message}, true)
}

// stream is the writer of one output of the response.
func (r *response) stream(kind FrameType) io.Writer {
	return streamWriter{response: r, kind: kind}
}

// streamWriter sends what is written to it as frames of one type, split at the frame limit.
type streamWriter struct {
	response *response
	kind     FrameType
}

// Write implements io.Writer.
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
