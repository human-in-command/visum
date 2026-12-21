// The thin client: send one request over the socket, replay the server's output as it arrives and answer its
// exit code. A failure of the transport is an error, never an exit code.

package ipc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
)

// noExit is the code answered beside an error: no command answered it.
const noExit = -1

// ErrServer is matched by the error of a request the server refused to run; its text says why.
var ErrServer = errors.New("ipc: the server refused the request")

// Forward runs req on the server listening at path, writes its output to stdout and stderr and returns its
// exit code. When err is not nil the exit code is -1 and means nothing; the request may or may not have run.
func Forward(ctx context.Context, path string, req Request, stdout, stderr io.Writer) (exitCode int, err error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return noExit, fmt.Errorf("ipc: connect to %s: %w", path, err)
	}
	return forward(ctx, conn, req, stdout, stderr)
}

// forward is Forward over an open connection, which it closes.
func forward(ctx context.Context, conn net.Conn, req Request, stdout, stderr io.Writer) (int, error) {
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	code, err := exchange(conn, req, stdout, stderr)
	if err != nil {
		if cause := ctx.Err(); cause != nil {
			return noExit, fmt.Errorf("ipc: %w", cause)
		}
		return noExit, err
	}
	return code, nil
}

// exchange sends the request and reads the answer up to its exit frame.
func exchange(conn io.ReadWriter, req Request, stdout, stderr io.Writer) (int, error) {
	payload, err := EncodeRequest(req)
	if err != nil {
		return noExit, err
	}
	data, err := EncodeFrame(Frame{Type: FrameRequest, Payload: payload})
	if err != nil {
		return noExit, err
	}
	if _, err := conn.Write(data); err != nil {
		return noExit, fmt.Errorf("ipc: send the request: %w", err)
	}
	for {
		frame, err := DecodeFrame(conn)
		if errors.Is(err, io.EOF) {
			return noExit, fmt.Errorf("ipc: the server closed before the exit code: %w", io.ErrUnexpectedEOF)
		}
		if err != nil {
			return noExit, fmt.Errorf("ipc: read the answer: %w", err)
		}
		switch frame.Type {
		case FrameStdout:
			_, err = stdout.Write(frame.Payload)
		case FrameStderr:
			_, err = stderr.Write(frame.Payload)
		case FrameExit:
			code, decodeErr := DecodeExit(frame.Payload)
			if decodeErr != nil {
				return noExit, decodeErr
			}
			return code, nil
		case FrameError:
			return noExit, fmt.Errorf("%w: %s", ErrServer, frame.Payload)
		case FrameRequest:
			return noExit, fmt.Errorf("%w: a request from the server", ErrBadFrame)
		}
		if err != nil {
			return noExit, fmt.Errorf("ipc: write the output: %w", err)
		}
	}
}
