package wire

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"strings"
)

var windows1252Extra = [32]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178,
}

// An unknown one is read as UTF-8; what is not valid is replaced.
func DecodeCharset(raw []byte, charset string) string {
	cs := strings.TrimSpace(charset)
	if len(cs) >= 2 && (cs[0] == '"' || cs[0] == '\'') && cs[len(cs)-1] == cs[0] {
		cs = strings.TrimSpace(cs[1 : len(cs)-1])
	}
	cs = strings.ReplaceAll(strings.ToLower(cs), "_", "-")
	switch cs {
	case "", "utf-8", "utf8", "us-ascii", "ascii", "ansi-x3.4-1968":
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	case "iso-8859-1", "iso8859-1", "iso88591", "latin1", "latin-1":
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			b.WriteRune(rune(ch))
		}
		return b.String()
	case "iso-8859-15", "iso8859-15", "iso885915", "latin9", "latin-9":
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			switch ch {
			case 0xA4:
				b.WriteRune('€')
			case 0xA6:
				b.WriteRune('Š')
			case 0xA8:
				b.WriteRune('š')
			case 0xB4:
				b.WriteRune('Ž')
			case 0xB8:
				b.WriteRune('ž')
			case 0xBC:
				b.WriteRune('Œ')
			case 0xBD:
				b.WriteRune('œ')
			case 0xBE:
				b.WriteRune('Ÿ')
			default:
				b.WriteRune(rune(ch))
			}
		}
		return b.String()
	case "windows-1252", "windows1252", "win-1252", "cp-1252", "cp1252":
		var b strings.Builder
		b.Grow(len(raw))
		for _, ch := range raw {
			if ch >= 0x80 && ch <= 0x9F {
				b.WriteRune(windows1252Extra[ch-0x80])
			} else {
				b.WriteRune(rune(ch))
			}
		}
		return b.String()
	default:
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
}

var HeaderWords = mime.WordDecoder{
	CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
		raw, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		return strings.NewReader(DecodeCharset(raw, charset)), nil
	},
}

// An encoded word that cannot be decoded is kept as it is.
func DecodeHeader(raw string) string {
	if raw == "" {
		return ""
	}
	decoded, err := HeaderWords.DecodeHeader(raw)
	if err != nil {
		return raw
	}
	return decoded
}

// What cannot be decoded is given as it is.
func DecodeTransfer(raw []byte, encoding string) []byte {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		cleaned := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, string(raw))
		if decoded, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
			return decoded
		}
		if decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(cleaned, "=")); err == nil {
			return decoded
		}
		return raw
	case "quoted-printable":
		decoded, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw)))
		if err == nil {
			return decoded
		}
		return raw
	default:
		return raw
	}
}

func PartFileName(dispName, paramName string) string {
	if name := strings.TrimSpace(DecodeHeader(dispName)); name != "" {
		return name
	}
	return strings.TrimSpace(DecodeHeader(paramName))
}
