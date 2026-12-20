// Plain-text helpers shared by the adapters: cuts by rune, safe file names, references fit for a path.

package wire

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var controlCharsRe = regexp.MustCompile(`[\x00-\x1f\x7f]+`)

// TruncateRunes cuts s to at most maxRunes runes, the way a Python slice cuts code points. Zero or less keeps it whole.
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

// SafeFileName is a name that can be stored: no directory, no control character, no leading dot.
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

// IsAllDigits says that s is made of ASCII digits, and is not empty.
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

// HasUnsafeRefChars says that a received reference cannot be put in a URL path, a query or a command as it is.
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

// QuotePath encodes one reference as a path segment the way Python's `quote(ref, safe="")` does: only letters, digits
// and `_.-~` stay as they are, so `@` becomes `%40`.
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
