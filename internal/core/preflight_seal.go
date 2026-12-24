// The hashed bytes are Python's, so a pre-flight confirmed by either implementation is consumed by the other.
// A text that is not valid UTF-8 has no seal: its seal is "", which no check accepts.

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"unicode/utf8"
)

// Length of a seal, in hexadecimal characters.
const sealLength = sha256.Size * 2

// "" when the text is not valid UTF-8.
func sealOf(text string) string {
	if !utf8.ValidString(text) {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func isSeal(text string) bool {
	if len(text) != sealLength {
		return false
	}
	for i := 0; i < len(text); i++ {
		if c := text[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Two absent seals are not the same seal.
func sameSeal(confirmed, actual string) bool { return isSeal(confirmed) && confirmed == actual }

// Blanks are the ones Python strips, the information separators U+001C to U+001F included.
func SealedText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimFunc(text, searchSpace)
}

func SealText(text string) string { return sealOf(SealedText(text)) }

func SealedReactionText(reaction string, remove bool) string {
	if remove {
		return "-" + reaction
	}
	return "+" + reaction
}

func SealedMembers(members []string) []string {
	out := []string{}
	for _, member := range members {
		if key := foldKey(member); key != "" {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// "" when no member is known: an empty composition confirms nothing.
func SealMembers(members []string) string {
	sealed := SealedMembers(members)
	if len(sealed) == 0 {
		return ""
	}
	return sealOf(strings.Join(sealed, "\n"))
}
