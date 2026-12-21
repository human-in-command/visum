package ipc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
)

// pipeListener is an in-memory net.Listener over net.Pipe: no socket file, no port.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// Close is called once by Serve's cancel hook, or once on an accept failure.
func (l *pipeListener) Close() error { close(l.closed); return nil }

func (l *pipeListener) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "unix"} }

func (l *pipeListener) dial() net.Conn {
	client, server := net.Pipe()
	l.conns <- server
	return client
}

// startServer serves run over a pipeListener. The server is stopped, and waited for, by the returned function
// or else when the test ends.
func startServer(t *testing.T, run Runner) (*pipeListener, func()) {
	t.Helper()
	l := &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, l, run) }()
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	t.Cleanup(stop)
	return l, stop
}

// journal records the chunks of both outputs in the order they arrive.
type journal struct {
	name    string
	entries *[]string
}

func (j journal) Write(p []byte) (int, error) {
	*j.entries = append(*j.entries, j.name+":"+string(p))
	return len(p), nil
}

func TestForwardStreamOrderAndExitCodes(t *testing.T) {
	for _, want := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 42} {
		l, _ := startServer(t, func(_ context.Context, req Request, stdout, stderr io.Writer) int {
			_, _ = io.WriteString(stdout, req.Args[0])
			_, _ = stderr.Write(req.Stdin)
			_, _ = io.WriteString(stdout, req.Env["VISUM_LANG"])
			return want
		})
		var entries []string
		req := Request{Args: []string{"one"}, Stdin: []byte("two"), Env: map[string]string{"VISUM_LANG": "fr"}}
		code, err := forward(context.Background(), l.dial(), req,
			journal{"out", &entries}, journal{"err", &entries})
		if err != nil || code != want {
			t.Fatalf("got %d, %v, want %d", code, err, want)
		}
		if !slices.Equal(entries, []string{"out:one", "err:two", "out:fr"}) {
			t.Errorf("order: %q", entries)
		}
	}
}

func TestForwardSplitsLargeOutput(t *testing.T) {
	sent := bytes.Repeat([]byte("0123456789"), MaxOutputFrame/4)
	l, _ := startServer(t, func(_ context.Context, _ Request, stdout, _ io.Writer) int {
		if n, err := stdout.Write(sent); n != len(sent) || err != nil {
			return 1
		}
		return 0
	})
	var got bytes.Buffer
	code, err := forward(context.Background(), l.dial(), Request{}, &got, io.Discard)
	if err != nil || code != 0 || !bytes.Equal(got.Bytes(), sent) {
		t.Errorf("got %d, %v, %d bytes", code, err, got.Len())
	}
}

func TestPanicIsExitOneAndServerSurvives(t *testing.T) {
	l, _ := startServer(t, func(_ context.Context, req Request, _, _ io.Writer) int {
		if len(req.Args) > 0 {
			panic("secret value")
		}
		return 0
	})
	var errOut bytes.Buffer
	code, err := forward(context.Background(), l.dial(), Request{Args: []string{"boom"}}, io.Discard, &errOut)
	if err != nil || code != 1 || strings.Contains(errOut.String(), "secret") {
		t.Errorf("panic: got %d, %v, %q", code, err, errOut.String())
	}
	if code, err := forward(context.Background(), l.dial(), Request{}, io.Discard, io.Discard); err != nil || code != 0 {
		t.Errorf("after the panic: %d, %v", code, err)
	}
}

func TestOutputIsRefusedAfterReturn(t *testing.T) {
	var late io.Writer
	l, _ := startServer(t, func(_ context.Context, _ Request, stdout, _ io.Writer) int {
		late = stdout
		return 0
	})
	if _, err := forward(context.Background(), l.dial(), Request{}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := late.Write([]byte("x")); err == nil {
		t.Error("a write after the exit frame succeeded")
	}
}

func TestServerRefusesBadRequest(t *testing.T) {
	l, _ := startServer(t, func(context.Context, Request, io.Writer, io.Writer) int {
		t.Error("the runner ran")
		return 0
	})
	conn := l.dial()
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write(rawFrame(byte(FrameStdout), 0, "")); err != nil {
		t.Fatal(err)
	}
	frame, err := DecodeFrame(conn)
	if err != nil || frame.Type != FrameError {
		t.Errorf("got %+v, %v", frame, err)
	}
}

func TestCancelReleasesSilentClient(t *testing.T) {
	l, stop := startServer(t, func(context.Context, Request, io.Writer, io.Writer) int { return 0 })
	// The client sends nothing. It only reads, so that the server's refusal does not wait.
	conn := l.dial()
	defer func() { _ = conn.Close() }()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, conn)
	}()
	stop()
	<-done
}

// answer plays a server that reads the request, sends raw bytes and closes.
func answer(data []byte) net.Conn {
	client, server := net.Pipe()
	go func() {
		defer func() { _ = server.Close() }()
		if _, err := DecodeFrame(server); err == nil && len(data) > 0 {
			_, _ = server.Write(data)
		}
	}()
	return client
}

func TestForwardTransportFailures(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want error
	}{
		"closed without exit": {nil, io.ErrUnexpectedEOF},
		"output then closed":  {rawFrame(byte(FrameStdout), 1, "x"), io.ErrUnexpectedEOF},
		"truncated":           {rawFrame(byte(FrameExit), 4, "x"), ErrTruncatedFrame},
		"unknown type":        {rawFrame(99, 0, ""), ErrUnknownFrame},
		"server refusal":      {rawFrame(byte(FrameError), 2, "no"), ErrServer},
		"request from server": {rawFrame(byte(FrameRequest), 0, ""), ErrBadFrame},
		"short exit":          {rawFrame(byte(FrameExit), 1, "x"), ErrBadFrame},
	}
	for name, c := range cases {
		code, err := forward(context.Background(), answer(c.data), Request{}, io.Discard, io.Discard)
		if !errors.Is(err, c.want) || code != noExit {
			t.Errorf("%s: got %d, %v", name, code, err)
		}
	}
}

func TestForwardCancelled(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = server.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := forward(ctx, client, Request{}, io.Discard, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
