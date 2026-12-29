package wire

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime/quotedprintable"
)

func EncodeQuotedPrintable(text string) ([]byte, error) {
	var buf bytes.Buffer
	qw := quotedprintable.NewWriter(&buf)
	if _, err := io.WriteString(qw, text); err != nil {
		return nil, err
	}
	if err := qw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func WriteWrappedBase64(w io.Writer, data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	for i := 0; i < len(encoded); i += 76 {
		end := min(i+76, len(encoded))
		if _, err := io.WriteString(w, encoded[i:end]+"\r\n"); err != nil {
			return err
		}
	}
	return nil
}

func NormalizeCRLF(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw) + 64)
	for i, b := range raw {
		if b == '\n' && (i == 0 || raw[i-1] != '\r') {
			out.WriteString("\r\n")
			continue
		}
		out.WriteByte(b)
	}
	return out.Bytes()
}
