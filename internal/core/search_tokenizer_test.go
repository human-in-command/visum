// Pure unit tests of the HuggingFace tokenizer.json pipeline (Unigram SentencePiece, Precompiled
// double-array trie normalizer, Metaspace, TemplateProcessing, truncation, padding, and WordPiece).
package core

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

// e5FixtureTokenizerJSON is a compact synthetic SentencePiece Unigram tokenizer matching the
// structure of Xenova/multilingual-e5-small (XLM-RoBERTa).
const e5FixtureTokenizerJSON = `{
  "added_tokens": [
    {"id": 0, "content": "<s>", "special": true},
    {"id": 1, "content": "<pad>", "special": true},
    {"id": 2, "content": "</s>", "special": true},
    {"id": 3, "content": "<unk>", "special": true}
  ],
  "normalizer": {
    "type": "Sequence",
    "normalizers": [
      {"type": "Replace", "pattern": {"Regex": " {2,}"}, "content": " "}
    ]
  },
  "pre_tokenizer": {
    "type": "Metaspace",
    "replacement": "▁",
    "add_prefix_space": true
  },
  "post_processor": {
    "type": "TemplateProcessing",
    "single": [
      {"SpecialToken": {"id": "<s>", "type_id": 0}},
      {"Sequence": {"id": "A", "type_id": 0}},
      {"SpecialToken": {"id": "</s>", "type_id": 0}}
    ],
    "special_tokens": {
      "<s>": {"id": "<s>", "ids": [0], "tokens": ["<s>"]},
      "</s>": {"id": "</s>", "ids": [2], "tokens": ["</s>"]}
    }
  },
  "model": {
    "type": "Unigram",
    "unk_id": 3,
    "vocab": [
      ["<s>", 0.0],
      ["<pad>", 0.0],
      ["</s>", 0.0],
      ["<unk>", 0.0],
      ["▁", -4.0],
      ["▁query", -2.0],
      ["▁passage", -2.0],
      [":", -3.0],
      ["▁hello", -1.5],
      ["▁hel", -4.5],
      ["lo", -4.5],
      ["▁world", -1.8],
      ["▁bonjour", -1.6]
    ]
  }
}`

func TestUnigramTokenizerPrefixesAndBatchPadding(t *testing.T) {
	tok, err := ParseTokenizerJSON([]byte(e5FixtureTokenizerJSON))
	if err != nil {
		t.Fatalf("parse tokenizer: %v", err)
	}
	queryPrefix, err := ModelPrefix(DefaultSearchModel, EmbedQuery)
	if err != nil || queryPrefix != "query: " {
		t.Fatalf("query prefix: %q err %v", queryPrefix, err)
	}
	docPrefix, err := ModelPrefix(DefaultSearchModel, EmbedDocument)
	if err != nil || docPrefix != "passage: " {
		t.Fatalf("doc prefix: %q err %v", docPrefix, err)
	}
	// Viterbi prefers ▁hello (-1.5) over ▁hel (-4.5) + lo (-4.5).
	gotQuery := tok.Encode(queryPrefix+"hello   world", DefaultMaxTokens)
	wantQuery := []int64{0, 5, 7, 8, 11, 2}
	if !reflect.DeepEqual(gotQuery, wantQuery) {
		t.Errorf("query ids: got %v, want %v", gotQuery, wantQuery)
	}
	batch := tok.EncodeBatch([]string{
		queryPrefix + "hello world",
		docPrefix + "bonjour",
	}, DefaultMaxTokens)
	if batch.BatchSize != 2 || batch.SeqLen != 6 {
		t.Fatalf("batch shape: (%d, %d)", batch.BatchSize, batch.SeqLen)
	}
	wantRow1 := []int64{0, 6, 7, 12, 2, 1}
	wantMask1 := []int64{1, 1, 1, 1, 1, 0}
	if !reflect.DeepEqual(batch.InputIDs[6:12], wantRow1) {
		t.Errorf("padded row 1 ids: got %v, want %v", batch.InputIDs[6:12], wantRow1)
	}
	if !reflect.DeepEqual(batch.AttentionMask[6:12], wantMask1) {
		t.Errorf("padded row 1 mask: got %v, want %v", batch.AttentionMask[6:12], wantMask1)
	}
}

func TestUnigramUnknownFusionAndTruncation(t *testing.T) {
	tok, err := ParseTokenizerJSON([]byte(e5FixtureTokenizerJSON))
	if err != nil {
		t.Fatalf("parse tokenizer: %v", err)
	}
	// Multiple consecutive unknown runes collapse into a single <unk> token (id 3).
	ids := tok.Encode("xyz", DefaultMaxTokens)
	// Metaspace adds "▁" (id 4), then "x","y","z" each miss and fuse into one <unk> (id 3).
	want := []int64{0, 4, 3, 2}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("unk fusion: got %v, want %v", ids, want)
	}
	// Truncation preserves opening <s> and closing </s> within maxLength.
	truncated := tok.Encode("query: hello world bonjour", 4)
	if len(truncated) != 4 || truncated[0] != 0 || truncated[3] != 2 {
		t.Errorf("truncated ids: got %v, want len 4 bounded by 0..2", truncated)
	}
}

func TestPrecompiledCharsMapNormalizer(t *testing.T) {
	// Build a minimal valid Darts-clone double-array trie mapping single ASCII byte 'A' (0x41) to "a".
	// Root unit at index 0 has offset 1 (1 << 10); node for byte 'A' is at 0 ^ 1 ^ 0x41 = 0x40 = 64,
	// with label 0x41, has_leaf bit (1<<8), and offset 1 -> leaf at 64 ^ 1 = 65 holding value 0.
	trie := make([]uint32, 66)
	trie[0] = 1 << 10
	trie[64] = uint32('A') | (1 << 8) | (1 << 10)
	trie[65] = 0 // offset 0 in normalized table -> "a\x00"
	buf := make([]byte, 4+len(trie)*4+2)
	binary.LittleEndian.PutUint32(buf[:4], uint32(len(trie)*4))
	for i, u := range trie {
		binary.LittleEndian.PutUint32(buf[4+4*i:8+4*i], u)
	}
	buf[4+len(trie)*4] = 'a'
	buf[4+len(trie)*4+1] = 0

	norm, err := parsePrecompiledNormalizer(base64.StdEncoding.EncodeToString(buf))
	if err != nil {
		t.Fatalf("parse precompiled: %v", err)
	}
	if got := norm.Normalize("ABAC"); got != "aBaC" {
		t.Errorf("normalized: got %q, want %q", got, "aBaC")
	}
	if _, err := parsePrecompiledNormalizer("not-valid-base64!!!"); !errors.Is(err, ErrInvalidPrecompiledMap) {
		t.Errorf("invalid base64: err %v", err)
	}
}

func TestWordPieceTokenizer(t *testing.T) {
	raw := `{
	  "added_tokens": [
	    {"id": 0, "content": "[PAD]", "special": true},
	    {"id": 1, "content": "[UNK]", "special": true},
	    {"id": 2, "content": "[CLS]", "special": true},
	    {"id": 3, "content": "[SEP]", "special": true}
	  ],
	  "normalizer": {"type": "Lowercase"},
	  "pre_tokenizer": {"type": "BertPreTokenizer"},
	  "post_processor": {
	    "type": "TemplateProcessing",
	    "single": [
	      {"SpecialToken": {"id": "[CLS]"}},
	      {"Sequence": {"id": "A"}},
	      {"SpecialToken": {"id": "[SEP]"}}
	    ],
	    "special_tokens": {
	      "[CLS]": {"id": "[CLS]", "ids": [2]},
	      "[SEP]": {"id": "[SEP]", "ids": [3]}
	    }
	  },
	  "model": {
	    "type": "WordPiece",
	    "unk_token": "[UNK]",
	    "continuing_subword_prefix": "##",
	    "vocab": {
	      "[PAD]": 0, "[UNK]": 1, "[CLS]": 2, "[SEP]": 3,
	      "play": 4, "##ing": 5, "!": 6
	    }
	  }
	}`
	tok, err := ParseTokenizerJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parse wordpiece: %v", err)
	}
	got := tok.Encode("Playing! Unknown", DefaultMaxTokens)
	want := []int64{2, 4, 5, 6, 1, 3}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wordpiece ids: got %v, want %v", got, want)
	}
}

func TestTokenizerRejectsInvalidJSON(t *testing.T) {
	if _, err := ParseTokenizerJSON([]byte(`{bad`)); !errors.Is(err, ErrInvalidTokenizer) {
		t.Errorf("bad json: err %v", err)
	}
	if _, err := ParseTokenizerJSON([]byte(`{"model":{"type":"BPE","vocab":{}}}`)); !errors.Is(err, ErrInvalidTokenizer) {
		t.Errorf("unsupported model: err %v", err)
	}
}
