package wire

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var controlCharsRe = regexp.MustCompile(`[\x00-\x1f\x7f]+`)

// Cuts code points, as a Python slice does. Zero or less keeps it whole.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for index := range s {
		if count == maxRunes {
			return s[:index]
		}
		count++
	}
	return s
}

func SafeFileName(name string) string {
	clean := strings.ReplaceAll(name, "\x00", "")
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = path.Base(clean)
	clean = controlCharsRe.ReplaceAllString(clean, "_")
	clean = strings.TrimSpace(clean)
	clean = strings.TrimLeft(clean, ".")
	if clean == "" || clean == "/" {
		return "attachment"
	}
	return clean
}

func IsAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func HasUnsafeRefChars(s string) bool {
	if strings.Contains(s, "..") {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return true
		}
		if strings.ContainsRune(`/\?#%`, r) {
			return true
		}
	}
	return false
}

// Encodes as Python's quote(ref, safe="") does: `@` becomes `%40`.
func QuotePath(segment string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}
