// Stdio JSON-RPC 2.0 framing over an injected io.Reader/io.Writer: newline-delimited JSON messages, no logs
// or diagnostics ever written to stdout, and lines read safely through bufio.Reader rather than the default
// 64 KB cap of bufio.Scanner.

package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	// lineLimit bounds the length of one inbound JSON-RPC line so a runaway input never exhausts memory.
	lineLimit = 1 << 20 // 1 MB
)

// errLineTooLarge marks an inbound line longer than lineLimit: the framing has discarded it up to its newline
// and the server keeps serving the following lines.
var errLineTooLarge = fmt.Errorf("mcp: line exceeds %d bytes", lineLimit)

// framing reads newline-delimited JSON-RPC messages from an io.Reader and writes newline-delimited JSON-RPC
// messages to an io.Writer. Nothing ever goes to stdout: callers inject both ends. readLine accumulates at
// most lineLimit bytes before giving up and discarding the rest of the line, so a malicious or broken caller
// cannot exhaust memory through an unbounded line. Writes go through writeLine, guarded by one mutex:
// JSON-RPC responses and server-push notifications share the framing and can never interleave on the wire.
type framing struct {
	reader *bufio.Reader
	writer *bufio.Writer
	mu     sync.Mutex
}

// newFraming wraps r and w for line-delimited JSON-RPC framing. w is buffered: callers flush to emit.
func newFraming(r io.Reader, w io.Writer) *framing {
	return &framing{
		reader: bufio.NewReaderSize(r, lineLimit),
		writer: bufio.NewWriterSize(w, lineLimit),
	}
}

// readLine reads one newline-delimited JSON-RPC line of at most lineLimit bytes, accumulated chunk by chunk
// through ReadSlice so no oversize line is ever buffered whole. When the line is longer: if its newline has
// already been read (or the input ended), errLineTooLarge is returned directly; otherwise the rest of the
// line is discarded up to its newline first, so the following line is never eaten. The framing stays usable
// for the next line either way. The returned line has no trailing newline.
func (f *framing) readLine() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := f.reader.ReadSlice('\n')
		buf = append(buf, chunk...)
		switch {
		case err == nil:
			if len(buf) > lineLimit {
				return nil, errLineTooLarge
			}
			return bytes.TrimRight(buf, "\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			if len(buf) > lineLimit {
				return nil, f.discardRestOfLine()
			}
			continue
		case errors.Is(err, io.EOF):
			if len(buf) == 0 {
				return nil, io.EOF
			}
			if len(buf) > lineLimit {
				return nil, errLineTooLarge
			}
			return bytes.TrimRight(buf, "\n"), nil
		default:
			return nil, err
		}
	}
}

// discardRestOfLine drains the remainder of an oversize line up to (and including) its newline, then reports
// errLineTooLarge. A reader error other than a full buffer or a clean EOF is reported instead.
func (f *framing) discardRestOfLine() error {
	for {
		_, err := f.reader.ReadSlice('\n')
		switch {
		case err == nil || errors.Is(err, io.EOF):
			return errLineTooLarge
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return err
		}
	}
}

// writeMessage marshals v as JSON (unescaped HTML, one line) and writes it followed by a newline. It does not
// flush: callers flush when a full response is ready.
func (f *framing) writeMessage(v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	line := bytes.TrimRight(b.Bytes(), "\n")
	_, err := f.writer.Write(append(line, '\n'))
	return err
}

// flush writes any buffered response bytes to the underlying writer.
func (f *framing) flush() error {
	return f.writer.Flush()
}

// writeLine marshals v as one JSON-RPC message and emits it atomically: the mutex is held across write and
// flush so a concurrent writer on the same framing (a response or a notification) never interleaves bytes.
func (f *framing) writeLine(v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.writeMessage(v); err != nil {
		return err
	}
	return f.flush()
}

// RawRequest is one inbound JSON-RPC 2.0 message kept uninterpreted until the server dispatches it.
type RawRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
}

// RawResponse is one outbound JSON-RPC 2.0 message.
type RawResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// JSONRPCError is the error object of a JSON-RPC 2.0 response.
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Error implements the error interface so tool handlers can return a protocol-level JSON-RPC error
// (such as NewInvalidParamsError) without falling back to a ToolResult failure.
func (e *JSONRPCError) Error() string {
	if e == nil {
		return ""
	}
	if detail, ok := e.Data.(string); ok && detail != "" {
		return e.Message + ": " + detail
	}
	return e.Message
}

// hasID reports whether raw designates a JSON-RPC request (an id is present) rather than a notification
// (no id, which never gets a response).
func hasID(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	return v != nil
}

// NewInvalidRequestError wraps a reason into a -32600 Invalid Request error for an inbound message that is not
// a valid Request object.
func NewInvalidRequestError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32600, Message: "Invalid Request", Data: reason}
}

// NewParseError builds a -32700 Parse Error for an unparseable JSON message.
func NewParseError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32700, Message: "Parse error", Data: reason}
}

// NewMethodNotFoundError builds a -32601 Method Not Found error for method.
func NewMethodNotFoundError(method string) *JSONRPCError {
	return &JSONRPCError{Code: -32601, Message: "Method not found", Data: method}
}

// NewInvalidParamsError builds a -32602 Invalid Params error for a reason.
func NewInvalidParamsError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32602, Message: "Invalid params", Data: reason}
}

// NewInternalError builds a -32603 Internal error for a failure on the server side, such as a result that
// cannot be encoded.
func NewInternalError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32603, Message: "Internal error", Data: reason}
}
