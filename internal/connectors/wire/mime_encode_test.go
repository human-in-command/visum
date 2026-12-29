package wire

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestEncodeQuotedPrintable(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "ascii", in: "hello world", want: "hello world"},
		{name: "utf8 accented", in: "caf\u00e9", want: "caf=C3=A9"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EncodeQuotedPrintable(tc.in)
			if err != nil {
				t.Fatalf("EncodeQuotedPrintable(%q) error: %v", tc.in, err)
			}
			if string(got) != tc.want {
				t.Fatalf("EncodeQuotedPrintable(%q) = %q, want %q", tc.in, string(got), tc.want)
			}
		})
	}
}

func TestWriteWrappedBase64(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		if err := WriteWrappedBase64(&buf, nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("got %q, want empty output", buf.String())
		}
	})

	t.Run("short single line", func(t *testing.T) {
		var buf bytes.Buffer
		if err := WriteWrappedBase64(&buf, []byte("hello")); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := base64.StdEncoding.EncodeToString([]byte("hello")) + "\r\n"
		if buf.String() != want {
			t.Fatalf("got %q, want %q", buf.String(), want)
		}
	})

	t.Run("wraps at 76 chars", func(t *testing.T) {
		data := bytes.Repeat([]byte("a"), 60)
		var buf bytes.Buffer
		if err := WriteWrappedBase64(&buf, data); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		encoded := base64.StdEncoding.EncodeToString(data)
		want := encoded[:76] + "\r\n" + encoded[76:] + "\r\n"
		if buf.String() != want {
			t.Fatalf("got %q, want %q", buf.String(), want)
		}
		for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\r\n"), "\r\n") {
			if len(line) > 76 {
				t.Fatalf("line length %d exceeds 76: %q", len(line), line)
			}
		}
	})
}

func TestNormalizeCRLF(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "bare LF", in: "a\nb\nc", want: "a\r\nb\r\nc"},
		{name: "existing CRLF preserved", in: "a\r\nb\r\n", want: "a\r\nb\r\n"},
		{name: "leading LF", in: "\nab", want: "\r\nab"},
		{name: "mixed line endings", in: "a\r\nb\nc\r\n\nd", want: "a\r\nb\r\nc\r\n\r\nd"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := string(NormalizeCRLF([]byte(tc.in)))
			if got != tc.want {
				t.Fatalf("NormalizeCRLF(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
