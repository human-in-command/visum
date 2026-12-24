// Only JSON-RPC goes to stdout. Lines are read with bufio.Reader: the 64 KB cap of bufio.Scanner is too small.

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
	lineLimit = 1 << 20
)

// The framing discards the line up to its newline: the server keeps serving the next line.
var errLineTooLarge = fmt.Errorf("mcp: line exceeds %d bytes", lineLimit)

// readLine caps a line at lineLimit: a broken caller cannot exhaust memory.
// writeLine holds one mutex: responses and notifications never interleave on the wire.
type framing struct {
	reader *bufio.Reader
	writer *bufio.Writer
	mu     sync.Mutex
}

func newFraming(r io.Reader, w io.Writer) *framing {
	return &framing{
		reader: bufio.NewReaderSize(r, lineLimit),
		writer: bufio.NewWriterSize(w, lineLimit),
	}
}

// The rest of an oversize line is discarded up to its newline, so the next line is never eaten.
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

// Does not flush: callers flush when a full response is ready.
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

func (f *framing) flush() error {
	return f.writer.Flush()
}

func (f *framing) writeLine(v any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.writeMessage(v); err != nil {
		return err
	}
	return f.flush()
}

type RawRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
}

type RawResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Lets a tool handler return a protocol error, not a ToolResult failure.
func (e *JSONRPCError) Error() string {
	if e == nil {
		return ""
	}
	if detail, ok := e.Data.(string); ok && detail != "" {
		return e.Message + ": " + detail
	}
	return e.Message
}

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

func NewInvalidRequestError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32600, Message: "Invalid Request", Data: reason}
}

func NewParseError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32700, Message: "Parse error", Data: reason}
}

func NewMethodNotFoundError(method string) *JSONRPCError {
	return &JSONRPCError{Code: -32601, Message: "Method not found", Data: method}
}

func NewInvalidParamsError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32602, Message: "Invalid params", Data: reason}
}

func NewInternalError(reason string) *JSONRPCError {
	return &JSONRPCError{Code: -32603, Message: "Internal error", Data: reason}
}
