package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadLineFraming(t *testing.T) {
	f := newFraming(strings.NewReader("first\nsecond\nlast"), &bytes.Buffer{})
	first, err := f.readLine()
	if err != nil || string(first) != "first" {
		t.Fatalf("first line: got %q, %v", first, err)
	}
	second, err := f.readLine()
	if err != nil || string(second) != "second" {
		t.Fatalf("second line: got %q, %v", second, err)
	}
	last, err := f.readLine()
	if err != nil || string(last) != "last" {
		t.Fatalf("last line: got %q, %v", last, err)
	}
	if got, err := f.readLine(); got != nil || !errors.Is(err, io.EOF) {
		t.Fatalf("after last line: got %q, %v", got, err)
	}
}

func TestReadLineEmptyReader(t *testing.T) {
	f := newFraming(strings.NewReader(""), &bytes.Buffer{})
	if got, err := f.readLine(); got != nil || !errors.Is(err, io.EOF) {
		t.Fatalf("empty reader: got %q, %v", got, err)
	}
}

func TestReadLineOversizeLineIsDiscarded(t *testing.T) {
	input := strings.Repeat("x", lineLimit*2+7) + "\nclean line\n"
	f := newFraming(strings.NewReader(input), &bytes.Buffer{})
	if got, err := f.readLine(); got != nil || !errors.Is(err, errLineTooLarge) {
		t.Fatalf("oversize line: got %q, %v", got, err)
	}
	next, err := f.readLine()
	if err != nil || string(next) != "clean line" {
		t.Fatalf("line after oversize: got %q, %v", next, err)
	}
}

func TestDiscardRestOfLine(t *testing.T) {
	f := newFraming(strings.NewReader("discard me\nnext line\n"), &bytes.Buffer{})
	if err := f.discardRestOfLine(); !errors.Is(err, errLineTooLarge) {
		t.Fatalf("discard rest: got %v", err)
	}
	next, err := f.readLine()
	if err != nil || string(next) != "next line" {
		t.Fatalf("line after discard: got %q, %v", next, err)
	}
}

func TestWriteMessageEncodesCompactJSONWithoutHTMLEscaping(t *testing.T) {
	var out bytes.Buffer
	f := newFraming(strings.NewReader(""), &out)
	if err := f.writeMessage(map[string]any{"html": "<tag>&", "id": 7}); err != nil {
		t.Fatalf("write message: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("writeMessage should buffer until flush, got %q", out.String())
	}
	if err := f.flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	want := "{\"html\":\"<tag>&\",\"id\":7}\n"
	if out.String() != want {
		t.Fatalf("message: got %q, want %q", out.String(), want)
	}
}

func TestWriteLineFramesAndFlushes(t *testing.T) {
	var out bytes.Buffer
	f := newFraming(strings.NewReader(""), &out)
	if err := f.writeLine(map[string]string{"key": "value"}); err != nil {
		t.Fatalf("write line: %v", err)
	}
	want := "{\"key\":\"value\"}\n"
	if out.String() != want {
		t.Fatalf("line: got %q, want %q", out.String(), want)
	}
}

func TestHasIDPresenceChecks(t *testing.T) {
	cases := []struct {
		name string
		raw  json.RawMessage
		want bool
	}{
		{name: "nil", raw: nil, want: false},
		{name: "empty", raw: json.RawMessage(""), want: false},
		{name: "null", raw: json.RawMessage("null"), want: false},
		{name: "invalid", raw: json.RawMessage("{"), want: false},
		{name: "numeric", raw: json.RawMessage("7"), want: true},
		{name: "zero", raw: json.RawMessage("0"), want: true},
		{name: "string", raw: json.RawMessage(`"req-7"`), want: true},
	}
	for _, tc := range cases {
		if got := hasID(tc.raw); got != tc.want {
			t.Errorf("%s: hasID got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestJSONRPCErrorMethod(t *testing.T) {
	var nilErr *JSONRPCError
	if got := nilErr.Error(); got != "" {
		t.Fatalf("nil error: got %q", got)
	}
	if got := (&JSONRPCError{Message: "boom"}).Error(); got != "boom" {
		t.Fatalf("plain error: got %q", got)
	}
	if got := (&JSONRPCError{Message: "boom", Data: "detail"}).Error(); got != "boom: detail" {
		t.Fatalf("error with detail: got %q", got)
	}
	if got := (&JSONRPCError{Message: "boom", Data: ""}).Error(); got != "boom" {
		t.Fatalf("error with empty detail: got %q", got)
	}
	if got := (&JSONRPCError{Message: "boom", Data: 42}).Error(); got != "boom" {
		t.Fatalf("error with non-string detail: got %q", got)
	}
}

func TestJSONRPCErrorConstructors(t *testing.T) {
	cases := []struct {
		name    string
		err     *JSONRPCError
		code    int
		message string
		data    string
	}{
		{name: "parse", err: NewParseError("bad json"), code: -32700, message: "Parse error", data: "bad json"},
		{name: "invalid request", err: NewInvalidRequestError("missing method"), code: -32600, message: "Invalid Request", data: "missing method"},
		{name: "method not found", err: NewMethodNotFoundError("tools/missing"), code: -32601, message: "Method not found", data: "tools/missing"},
		{name: "invalid params", err: NewInvalidParamsError("bad params"), code: -32602, message: "Invalid params", data: "bad params"},
		{name: "internal", err: NewInternalError("boom"), code: -32603, message: "Internal error", data: "boom"},
	}
	for _, tc := range cases {
		if tc.err.Code != tc.code || tc.err.Message != tc.message || tc.err.Data != tc.data {
			t.Errorf("%s: got %+v", tc.name, tc.err)
		}
	}
}
