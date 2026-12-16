// The seals of a pre-flight (ported from `assistant/noyau/preflight.py`): what the owner's side confirmed, reduced to a
// SHA-256 that the write compares with what is about to leave. The bytes hashed are the ones Python hashes, so a
// pre-flight confirmed by one implementation is consumed by the other. Pure: texts in, hexadecimal digests out.
//
// A text that is not valid UTF-8 has no seal: Python cannot even hold it. Its seal is "", which no check accepts.

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"unicode/utf8"
)

// sealLength is the length of a SHA-256 digest in hexadecimal.
const sealLength = sha256.Size * 2

// sealOf is the hexadecimal SHA-256 of a text, "" when the text is not valid UTF-8.
func sealOf(text string) string {
	if !utf8.ValidString(text) {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// isSeal reports whether a text has the shape of a seal: 64 lower-case hexadecimal digits.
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

// sameSeal reports whether two seals are present, well formed and equal. Two absent seals are not the same seal.
func sameSeal(confirmed, actual string) bool { return isSeal(confirmed) && confirmed == actual }

// SealedText is a text as it is sealed (`normaliser_texte`): Unix line ends, outer blanks removed. The blanks are the
// ones Python removes, the information separators (U+001C to U+001F) included.
func SealedText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimFunc(text, searchSpace)
}

// SealText is the seal of a text (`hash_texte`), the one a confirmed pre-flight holds.
func SealText(text string) string { return sealOf(SealedText(text)) }

// SealedReactionText is what the pre-flight of a reaction seals (`texte_de_reaction`): the reaction, and whether it is
// set or removed.
func SealedReactionText(reaction string, remove bool) string {
	if remove {
		return "-" + reaction
	}
	return "+" + reaction
}

// SealedMembers is the composition of a chat as it is sealed (`membres_normalises`): sorted, case-folded, blanks and
// duplicates gone. A member without a safe address is written with its account id and counts as well.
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

// SealMembers is the seal of the composition of a chat (`empreinte_membres`), "" when no member is known: an empty
// composition confirms nothing.
func SealMembers(members []string) string {
	sealed := SealedMembers(members)
	if len(sealed) == 0 {
		return ""
	}
	return sealOf(strings.Join(sealed, "\n"))
}
