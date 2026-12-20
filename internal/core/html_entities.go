// The HTML references of a text, read as `html.unescape` of Python does: a text read again at the source is compared
// with the stored one, so both implementations must give the same characters. Pure.

package core

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// numericReference is a numeric reference, or a hexadecimal one without a digit, which is not a reference.
var numericReference = regexp.MustCompile(`&#(?:([0-9]+);?|[xX]([0-9a-fA-F]+);?|[xX];)`)

// UnescapeHTML replaces the references of a text by their characters, once. The standard library does the same but for
// the numeric references HTML forbids, such as `&#1;`: it gives their character, where Python gives nothing. It also reads
// `&#x;` as an unknown character, where Python leaves it as it is written.
func UnescapeHTML(text string) string {
	if !strings.Contains(text, "&") {
		return text
	}
	var out strings.Builder
	read := 0
	for _, at := range numericReference.FindAllStringSubmatchIndex(text, -1) {
		out.WriteString(html.UnescapeString(text[read:at[0]]))
		switch {
		case at[2] >= 0:
			out.WriteString(numericCharacter(text[at[2]:at[3]], 10))
		case at[4] >= 0:
			out.WriteString(numericCharacter(text[at[4]:at[5]], 16))
		default:
			out.WriteString(text[at[0]:at[1]])
		}
		read = at[1]
	}
	out.WriteString(html.UnescapeString(text[read:]))
	return out.String()
}

// numericCharacter is the character of a numeric reference, "" when HTML forbids it.
func numericCharacter(digits string, base int) string {
	code, err := strconv.ParseInt(digits, base, 32)
	if err != nil || code > unicode.MaxRune {
		return string(unicode.ReplacementChar)
	}
	if forbiddenReference(code) {
		return ""
	}
	return html.UnescapeString("&#" + strconv.FormatInt(code, 10) + ";") // the null, the surrogates and Windows-1252
}

// forbiddenReference says whether a code is a control or a noncharacter that no reference may name
// (`html._invalid_codepoints`, without the codes 0x80 to 0x9F, that HTML reads as Windows-1252).
func forbiddenReference(code int64) bool {
	switch {
	case code >= 0x1 && code <= 0x8, code == 0xB, code >= 0xE && code <= 0x1F, code == 0x7F:
		return true
	case code >= 0xFDD0 && code <= 0xFDEF:
		return true
	}
	return code&0xFFFE == 0xFFFE
}
