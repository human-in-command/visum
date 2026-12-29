package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestFramingReadLineAndOversizeRecovery(t *testing.T) {
	input := strings.NewReader("{\"a\":1}\n{\"b\":2}")
	f := newFraming(input, &bytes.Buffer{})
	line, err := f.readLine()
	if err != nil || string(line) != `{"a":1}` {
		t.Fatalf("first line: (%q, %v)", line, err)
	}
	line, err = f.readLine()
	if err != nil || string(line) != `{"b":2}` {
		t.Fatalf("eof line without newline: (%q, %v)", line, err)
	}
	if _, err := f.readLine(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}

	oversize := strings.Repeat("x", lineLimit+10) + "\nnext\n"
	fo := newFraming(strings.NewReader(oversize), &bytes.Buffer{})
	if _, err := fo.readLine(); !errors.Is(err, errLineTooLarge) {
		t.Fatalf("expected errLineTooLarge, got %v", err)
	}
	after, err := fo.readLine()
	if err != nil || string(after) != "next" {
		t.Fatalf("recovery line after oversize: (%q, %v)", after, err)
	}
}

func TestFramingWriteLineAndHTMLUnescaped(t *testing.T) {
	var out bytes.Buffer
	f := newFraming(strings.NewReader(""), &out)
	if err := f.writeLine(map[string]string{"url": "https://example.test?a=1&b=2"}); err != nil {
		t.Fatalf("writeLine: %v", err)
	}
	if got := out.String(); got != "{\"url\":\"https://example.test?a=1&b=2\"}\n" {
		t.Fatalf("writeLine output: %q", got)
	}
}

func TestHasIDAndJSONRPCErrors(t *testing.T) {
	if hasID(nil) || hasID(json.RawMessage(`null`)) || hasID(json.RawMessage(`invalid`)) {
		t.Fatal("expected nil/null/invalid IDs to return false")
	}
	if !hasID(json.RawMessage(`1`)) || !hasID(json.RawMessage(`"req-1"`)) {
		t.Fatal("expected numeric and string IDs to return true")
	}

	var nilErr *JSONRPCError
	if nilErr.Error() != "" {
		t.Fatalf("nil error string: %q", nilErr.Error())
	}
	if got := (&JSONRPCError{Code: -1, Message: "Boom", Data: "details"}).Error(); got != "Boom: details" {
		t.Fatalf("error with data: %q", got)
	}
	if got := (&JSONRPCError{Code: -1, Message: "Boom", Data: 42}).Error(); got != "Boom" {
		t.Fatalf("error with non-string data: %q", got)
	}

	cases := []struct {
		err  *JSONRPCError
		code int
	}{
		{NewInvalidRequestError("r"), -32600},
		{NewParseError("p"), -32700},
		{NewMethodNotFoundError("m"), -32601},
		{NewInvalidParamsError("x"), -32602},
		{NewInternalError("i"), -32603},
	}
	for _, tc := range cases {
		if tc.err.Code != tc.code {
			t.Fatalf("error code for %q: got %d, want %d", tc.err.Message, tc.err.Code, tc.code)
		}
	}
}
