// SentencePiece precompiled character map normalizer (Darts-clone double-array trie), ported from
// SentencePiece `normalizer.cc` and HuggingFace `tokenizers` so `multilingual-e5-small` and
// `paraphrase-multilingual-MiniLM-L12-v2` normalize Unicode identically in pure Go with zero C or
// Python dependencies. Pure: parses raw base64-decoded bytes in memory, no I/O.
package core

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrInvalidPrecompiledMap refuses a malformed SentencePiece precompiled_charsmap blob.
var ErrInvalidPrecompiledMap = errors.New("invalid precompiled charsmap")

// precompiledNormalizer runs longest-prefix replacement using a SentencePiece Darts-clone trie.
type precompiledNormalizer struct {
	trie       []uint32
	normalized []byte
}

// parsePrecompiledNormalizer decodes a base64-encoded SentencePiece precompiled_charsmap.
func parsePrecompiledNormalizer(encoded string) (*precompiledNormalizer, error) {
	if encoded == "" {
		return &precompiledNormalizer{}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: base64 decode: %w", ErrInvalidPrecompiledMap, err)
	}
	if len(raw) < 4 {
		return nil, fmt.Errorf("%w: truncated header", ErrInvalidPrecompiledMap)
	}
	trieBytes := binary.LittleEndian.Uint32(raw[:4])
	if trieBytes%4 != 0 || uint64(4)+uint64(trieBytes) > uint64(len(raw)) {
		return nil, fmt.Errorf("%w: invalid trie size %d", ErrInvalidPrecompiledMap, trieBytes)
	}
	count := int(trieBytes / 4)
	trie := make([]uint32, count)
	for i := 0; i < count; i++ {
		trie[i] = binary.LittleEndian.Uint32(raw[4+4*i : 8+4*i])
	}
	norm := make([]byte, len(raw)-4-int(trieBytes))
	copy(norm, raw[4+int(trieBytes):])
	return &precompiledNormalizer{trie: trie, normalized: norm}, nil
}

// Darts-clone DoubleArrayUnit bit accessors (frozen format in darts.h).
func dartsHasLeaf(unit uint32) bool { return ((unit >> 8) & 1) == 1 }
func dartsValue(unit uint32) uint32 { return unit & ((1 << 31) - 1) }
func dartsLabel(unit uint32) uint32 { return unit & ((1 << 31) | 0xFF) }
func dartsOffset(unit uint32) uint32 {
	return (unit >> 10) << ((unit & (1 << 9)) >> 6)
}

// longestPrefix returns the longest matching byte length and normalized string offset at the start
// of input, or (0, 0) when no rule matches.
func (p *precompiledNormalizer) longestPrefix(input string) (int, int) {
	if len(p.trie) == 0 || len(input) == 0 {
		return 0, 0
	}
	nodePos := uint32(0)
	unit := p.trie[nodePos]
	nodePos ^= dartsOffset(unit)
	longestLen := 0
	longestVal := 0
	for i := 0; i < len(input); i++ {
		b := input[i]
		if b == 0 {
			break
		}
		nodePos ^= uint32(b)
		if int(nodePos) >= len(p.trie) {
			break
		}
		unit = p.trie[nodePos]
		if dartsLabel(unit) != uint32(b) {
			break
		}
		nodePos ^= dartsOffset(unit)
		if dartsHasLeaf(unit) && int(nodePos) < len(p.trie) {
			longestLen = i + 1
			longestVal = int(dartsValue(p.trie[nodePos]))
		}
	}
	return longestLen, longestVal
}

// lookupNormalized reads the NUL-terminated replacement string starting at offset.
func (p *precompiledNormalizer) lookupNormalized(offset int) (string, bool) {
	if offset < 0 || offset >= len(p.normalized) {
		return "", false
	}
	end := offset
	for end < len(p.normalized) && p.normalized[end] != 0 {
		end++
	}
	return string(p.normalized[offset:end]), true
}

// Normalize transforms input by applying the longest matching rule at every byte position, passing
// unmatched valid UTF-8 runes through unchanged.
func (p *precompiledNormalizer) Normalize(input string) string {
	if len(p.trie) == 0 || input == "" {
		return input
	}
	var out strings.Builder
	out.Grow(len(input))
	for pos := 0; pos < len(input); {
		matchLen, valOffset := p.longestPrefix(input[pos:])
		if matchLen > 0 {
			if repl, ok := p.lookupNormalized(valOffset); ok {
				out.WriteString(repl)
				pos += matchLen
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(input[pos:])
		if r == utf8.RuneError && size == 1 {
			out.WriteRune(utf8.RuneError)
			pos++
			continue
		}
		out.WriteString(input[pos : pos+size])
		pos += size
	}
	return out.String()
}
