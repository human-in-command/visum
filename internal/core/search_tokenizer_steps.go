// Normalizer, pre-tokenizer, and post-processor steps for the pure-Go HuggingFace `tokenizer.json`
// pipeline (issue #486): Precompiled charsmap, Replace, Lowercase, WhitespaceSplit, Metaspace,
// BertPreTokenizer, and TemplateProcessing. Pure: stdlib only, zero I/O.
package core

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type rawNormalizer struct {
	Type                string            `json:"type"`
	Normalizers         []json.RawMessage `json:"normalizers"`
	PrecompiledCharsmap string            `json:"precompiled_charsmap"`
	Pattern             *rawPattern       `json:"pattern"`
	Content             string            `json:"content"`
}

type rawPattern struct {
	Regex  string `json:"Regex"`
	String string `json:"String"`
}

type rawPreTokenizer struct {
	Type           string            `json:"type"`
	Pretokenizers  []json.RawMessage `json:"pretokenizers"`
	Replacement    string            `json:"replacement"`
	AddPrefixSpace *bool             `json:"add_prefix_space"`
	PrependScheme  string            `json:"prepend_scheme"`
}

type rawPostProcessor struct {
	Type          string                            `json:"type"`
	Single        []rawTemplateEntry                `json:"single"`
	SpecialTokens map[string]rawTemplateSpecialInfo `json:"special_tokens"`
}

type rawTemplateEntry struct {
	SpecialToken *struct {
		ID string `json:"id"`
	} `json:"SpecialToken"`
	Sequence *struct {
		ID string `json:"id"`
	} `json:"Sequence"`
}

type rawTemplateSpecialInfo struct {
	ID  string  `json:"id"`
	IDs []int64 `json:"ids"`
}

type precompiledStep struct{ norm *precompiledNormalizer }

func (s precompiledStep) apply(text string) string { return s.norm.Normalize(text) }

type regexReplaceStep struct {
	re      *regexp.Regexp
	content string
}

func (s regexReplaceStep) apply(text string) string { return s.re.ReplaceAllString(text, s.content) }

type stringReplaceStep struct{ old, repl string }

func (s stringReplaceStep) apply(text string) string { return strings.ReplaceAll(text, s.old, s.repl) }

type lowercaseStep struct{}

func (lowercaseStep) apply(text string) string { return strings.ToLower(text) }

func (t *Tokenizer) loadNormalizers(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var spec rawNormalizer
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("%w: normalizer: %w", ErrInvalidTokenizer, err)
	}
	switch spec.Type {
	case "Sequence":
		for _, child := range spec.Normalizers {
			if err := t.loadNormalizers(child); err != nil {
				return err
			}
		}
	case "Precompiled":
		norm, err := parsePrecompiledNormalizer(spec.PrecompiledCharsmap)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidTokenizer, err)
		}
		t.normalizers = append(t.normalizers, precompiledStep{norm: norm})
	case "Replace":
		if spec.Pattern == nil {
			return nil
		}
		if spec.Pattern.Regex != "" {
			re, err := regexp.Compile(spec.Pattern.Regex)
			if err != nil {
				return fmt.Errorf("%w: normalizer regex: %w", ErrInvalidTokenizer, err)
			}
			t.normalizers = append(t.normalizers, regexReplaceStep{re: re, content: spec.Content})
		} else if spec.Pattern.String != "" {
			t.normalizers = append(t.normalizers, stringReplaceStep{old: spec.Pattern.String, repl: spec.Content})
		}
	case "Lowercase":
		t.normalizers = append(t.normalizers, lowercaseStep{})
	}
	return nil
}

type whitespaceSplitStep struct{}

func (whitespaceSplitStep) split(pieces []string) []string {
	out := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		out = append(out, strings.Fields(piece)...)
	}
	return out
}

type metaspaceStep struct {
	replacement    string
	addPrefixSpace bool
}

func (s metaspaceStep) split(pieces []string) []string {
	out := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if piece == "" {
			continue
		}
		var b strings.Builder
		b.Grow(len(piece) + len(s.replacement))
		if s.addPrefixSpace && !strings.HasPrefix(piece, " ") && !strings.HasPrefix(piece, s.replacement) {
			b.WriteString(s.replacement)
		}
		for _, r := range piece {
			if r == ' ' {
				b.WriteString(s.replacement)
			} else {
				b.WriteRune(r)
			}
		}
		out = append(out, splitBeforeMarker(b.String(), s.replacement)...)
	}
	return out
}

// splitBeforeMarker splits s at each occurrence of marker while keeping marker attached to the
// following chunk, matching HuggingFace Metaspace pre-tokenization.
func splitBeforeMarker(s, marker string) []string {
	if s == "" || marker == "" {
		return nil
	}
	out := []string{}
	start := 0
	for i := len(marker); i < len(s); {
		if strings.HasPrefix(s[i:], marker) {
			out = append(out, s[start:i])
			start = i
			i += len(marker)
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

type bertPreTokenizerStep struct{}

func (bertPreTokenizerStep) split(pieces []string) []string {
	out := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		for _, word := range strings.Fields(piece) {
			out = append(out, splitPunctuation(word)...)
		}
	}
	return out
}

func splitPunctuation(word string) []string {
	out := []string{}
	start := 0
	for i, r := range word {
		if unicode.IsPunct(r) || (r >= 33 && r <= 47) || (r >= 58 && r <= 64) ||
			(r >= 91 && r <= 96) || (r >= 123 && r <= 126) {
			if i > start {
				out = append(out, word[start:i])
			}
			out = append(out, string(r))
			start = i + utf8.RuneLen(r)
		}
	}
	if start < len(word) {
		out = append(out, word[start:])
	}
	return out
}

func (t *Tokenizer) loadPreTokenizers(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var spec rawPreTokenizer
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("%w: pre_tokenizer: %w", ErrInvalidTokenizer, err)
	}
	switch spec.Type {
	case "Sequence":
		for _, child := range spec.Pretokenizers {
			if err := t.loadPreTokenizers(child); err != nil {
				return err
			}
		}
	case "WhitespaceSplit":
		t.preToks = append(t.preToks, whitespaceSplitStep{})
	case "Metaspace":
		repl := spec.Replacement
		if repl == "" {
			repl = "▁"
		}
		addPrefix := true
		if spec.AddPrefixSpace != nil {
			addPrefix = *spec.AddPrefixSpace
		} else if spec.PrependScheme == "never" {
			addPrefix = false
		}
		t.preToks = append(t.preToks, metaspaceStep{replacement: repl, addPrefixSpace: addPrefix})
	case "BertPreTokenizer":
		t.preToks = append(t.preToks, bertPreTokenizerStep{})
	}
	return nil
}

func (t *Tokenizer) loadPostProcessor(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var spec rawPostProcessor
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("%w: post_processor: %w", ErrInvalidTokenizer, err)
	}
	if spec.Type != "TemplateProcessing" {
		return nil
	}
	for _, entry := range spec.Single {
		if entry.Sequence != nil {
			t.template = append(t.template, templateItem{isSequence: true})
			continue
		}
		if entry.SpecialToken != nil {
			info, ok := spec.SpecialTokens[entry.SpecialToken.ID]
			if ok && len(info.IDs) > 0 {
				t.template = append(t.template, templateItem{tokenID: info.IDs[0]})
			} else if id, found := t.specials[entry.SpecialToken.ID]; found {
				t.template = append(t.template, templateItem{tokenID: id})
			}
		}
	}
	return nil
}
