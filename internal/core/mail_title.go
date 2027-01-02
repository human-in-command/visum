package core

import (
	"strings"
	"unicode"
)

const NeutralMailTitle = "Mail conversation"

func isRegexSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func isASCIISpace(b byte) bool {
	return b == ' ' || (b >= '\t' && b <= '\r')
}

func matchSubjectPrefix(s string) int {
	if len(s) < 2 {
		return 0
	}
	b0, b1 := s[0]|0x20, s[1]|0x20
	if b0 == 'f' && b1 == 'w' {
		if len(s) >= 3 && s[2]|0x20 == 'd' {
			return 3
		}
		return 2
	}
	if (b0 == 'r' && b1 == 'e') || (b0 == 't' && b1 == 'r') ||
		(b0 == 'a' && b1 == 'w') || (b0 == 's' && b1 == 'v') {
		return 2
	}
	if len(s) >= 3 && s[0] == 0xc5 && s[1] == 0xbf && s[2]|0x20 == 'v' {
		return 3
	}
	return 0
}

func stripSubjectPrefixes(s string) string {
	i := 0
	for i < len(s) && isRegexSpace(s[i]) {
		i++
	}
	pos := 0
	for {
		n := matchSubjectPrefix(s[i:])
		if n == 0 {
			return s[pos:]
		}
		j := i + n
		for j < len(s) && isRegexSpace(s[j]) {
			j++
		}
		if j >= len(s) || s[j] != ':' {
			return s[pos:]
		}
		j++
		for j < len(s) && isRegexSpace(s[j]) {
			j++
		}
		i, pos = j, j
	}
}

func normalizeUnicodeSubject(s string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(lower))
	wordStart := -1
	wrote := false
	for i, r := range lower {
		if unicode.IsSpace(r) {
			if wordStart >= 0 {
				if wrote {
					b.WriteByte(' ')
				}
				b.WriteString(lower[wordStart:i])
				wrote = true
				wordStart = -1
			}
		} else if wordStart < 0 {
			wordStart = i
		}
	}
	if wordStart >= 0 {
		if wrote {
			b.WriteByte(' ')
		}
		b.WriteString(lower[wordStart:])
	}
	return b.String()
}

func normalizeASCIISubject(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := true
	wrote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isASCIISpace(c) {
			inSpace = true
			continue
		}
		if inSpace && wrote {
			b.WriteByte(' ')
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
		inSpace = false
		wrote = true
	}
	return b.String()
}

func NormalizeSubject(subject string) string {
	s := stripSubjectPrefixes(subject)
	needsCopy := false
	prevSpace := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return normalizeUnicodeSubject(s)
		}
		if isASCIISpace(c) {
			if c != ' ' || prevSpace {
				needsCopy = true
			}
			prevSpace = true
			continue
		}
		if c >= 'A' && c <= 'Z' {
			needsCopy = true
		}
		prevSpace = false
	}
	if prevSpace && len(s) > 0 {
		needsCopy = true
	}
	if !needsCopy {
		return s
	}
	return normalizeASCIISubject(s)
}

func ShownMailTitle(title string, readable []string) string {
	wanted, oldest := NormalizeSubject(title), ""
	for _, subject := range readable {
		normalized := NormalizeSubject(subject)
		if normalized == wanted {
			return title
		}
		if oldest == "" && normalized != "" {
			oldest = subject
		}
	}
	if oldest != "" {
		return oldest
	}
	return NeutralMailTitle
}
