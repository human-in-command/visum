// Pure-Go HuggingFace `tokenizer.json` tokenizer for local semantic search (issue #486): supports
// SentencePiece Unigram (Viterbi dynamic programming over the vocabulary pieces with Precompiled normalizer,
// Metaspace pre-tokenizer, and TemplateProcessing, as used by `multilingual-e5-small` and
// `paraphrase-multilingual-MiniLM-L12-v2`) and WordPiece (`##` continuing subwords). Pure: takes
// raw JSON bytes and text values, performs zero I/O, and produces padded int64 tensors ready for
// ONNX Runtime.
package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// DefaultMaxTokens is the maximum sequence length enforced by the embedder (matching `MAX_TOKENS`).
const DefaultMaxTokens = 512

// unigramUnkPenalty is SentencePiece's standard penalty below the minimum vocabulary score.
const unigramUnkPenalty = 10.0

// ErrInvalidTokenizer refuses a malformed or unsupported `tokenizer.json`.
var ErrInvalidTokenizer = errors.New("invalid tokenizer")

// TokenBatch holds padded, row-major int64 tensors for a batch of encoded texts.
type TokenBatch struct {
	InputIDs      []int64
	AttentionMask []int64
	TokenTypeIDs  []int64
	BatchSize     int
	SeqLen        int
}

// unigramPiece is what a Unigram vocabulary holds of one piece.
type unigramPiece struct {
	id    int64
	score float64
}

type normalizerStep interface {
	apply(text string) string
}

type preTokenizerStep interface {
	split(pieces []string) []string
}

type templateItem struct {
	isSequence bool
	tokenID    int64
}

// Tokenizer encodes texts into token ID sequences and padded ONNX input tensors.
type Tokenizer struct {
	modelType   string
	unkID       int64
	padID       int64
	unkScore    float64
	normalizers []normalizerStep
	preToks     []preTokenizerStep
	template    []templateItem
	specials    map[string]int64
	pieces      map[string]unigramPiece
	longest     int // the length in bytes of the longest piece
	wpVocab     map[string]int64
	wpPrefix    string
	wpMaxWord   int
}

type rawTokenizerFile struct {
	AddedTokens   []rawAddedToken `json:"added_tokens"`
	Normalizer    json.RawMessage `json:"normalizer"`
	PreTokenizer  json.RawMessage `json:"pre_tokenizer"`
	PostProcessor json.RawMessage `json:"post_processor"`
	Model         rawModel        `json:"model"`
}

type rawAddedToken struct {
	ID      int64  `json:"id"`
	Content string `json:"content"`
	Special bool   `json:"special"`
}

type rawModel struct {
	Type                    string          `json:"type"`
	UnkID                   *int64          `json:"unk_id"`
	UnkToken                string          `json:"unk_token"`
	ContinuingSubwordPrefix string          `json:"continuing_subword_prefix"`
	MaxInputCharsPerWord    int             `json:"max_input_chars_per_word"`
	Vocab                   json.RawMessage `json:"vocab"`
}

// ParseTokenizerJSON parses a HuggingFace `tokenizer.json` document into a ready Tokenizer.
func ParseTokenizerJSON(data []byte) (*Tokenizer, error) {
	var raw rawTokenizerFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTokenizer, err)
	}
	tok := &Tokenizer{
		modelType: raw.Model.Type,
		padID:     0,
		specials:  map[string]int64{},
	}
	for _, added := range raw.AddedTokens {
		if added.Special {
			tok.specials[added.Content] = added.ID
			if added.Content == "<pad>" || added.Content == "[PAD]" {
				tok.padID = added.ID
			}
		}
	}
	if err := tok.loadNormalizers(raw.Normalizer); err != nil {
		return nil, err
	}
	if err := tok.loadPreTokenizers(raw.PreTokenizer); err != nil {
		return nil, err
	}
	if err := tok.loadPostProcessor(raw.PostProcessor); err != nil {
		return nil, err
	}
	if err := tok.loadModel(raw.Model); err != nil {
		return nil, err
	}
	return tok, nil
}

func (t *Tokenizer) loadModel(model rawModel) error {
	switch model.Type {
	case "Unigram", "":
		return t.loadUnigramModel(model)
	case "WordPiece":
		return t.loadWordPieceModel(model)
	default:
		return fmt.Errorf("%w: unsupported model type %q", ErrInvalidTokenizer, model.Type)
	}
}

func (t *Tokenizer) loadUnigramModel(model rawModel) error {
	entries, err := unigramVocab(model.Vocab)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("%w: empty unigram vocab", ErrInvalidTokenizer)
	}
	if model.UnkID != nil {
		t.unkID = *model.UnkID
	}
	t.modelType = "Unigram"
	t.pieces = make(map[string]unigramPiece, len(entries))
	minScore := math.Inf(1)
	for id, entry := range entries {
		if entry.score < minScore {
			minScore = entry.score
		}
		if _, isSpecial := t.specials[entry.piece]; isSpecial || entry.piece == "" {
			continue
		}
		t.addPiece(entry.piece, int64(id), entry.score)
	}
	if math.IsInf(minScore, 1) {
		minScore = 0
	}
	t.unkScore = minScore - unigramUnkPenalty
	return nil
}

// addPiece records a piece; a piece listed twice keeps its best score, the first one on a tie.
func (t *Tokenizer) addPiece(piece string, id int64, score float64) {
	if held, ok := t.pieces[piece]; ok && score <= held.score {
		return
	}
	t.pieces[piece] = unigramPiece{id: id, score: score}
	t.longest = max(t.longest, len(piece))
}

func (t *Tokenizer) loadWordPieceModel(model rawModel) error {
	var vocab map[string]int64
	if err := json.Unmarshal(model.Vocab, &vocab); err != nil {
		return fmt.Errorf("%w: wordpiece vocab: %w", ErrInvalidTokenizer, err)
	}
	if len(vocab) == 0 {
		return fmt.Errorf("%w: empty wordpiece vocab", ErrInvalidTokenizer)
	}
	t.wpVocab = vocab
	t.wpPrefix = model.ContinuingSubwordPrefix
	if t.wpPrefix == "" {
		t.wpPrefix = "##"
	}
	t.wpMaxWord = model.MaxInputCharsPerWord
	if t.wpMaxWord <= 0 {
		t.wpMaxWord = 100
	}
	if model.UnkToken != "" {
		if id, ok := vocab[model.UnkToken]; ok {
			t.unkID = id
		}
	}
	if padID, ok := vocab["[PAD]"]; ok {
		t.padID = padID
	}
	return nil
}

// Encode converts a single text into token IDs, applying normalization, pre-tokenization, subword
// segmentation, post-processing template (e.g. `<s> ... </s>`), and truncation to maxLength.
func (t *Tokenizer) Encode(text string, maxLength int) []int64 {
	if maxLength <= 0 {
		maxLength = DefaultMaxTokens
	}
	normalized := text
	for _, step := range t.normalizers {
		normalized = step.apply(normalized)
	}
	pieces := []string{normalized}
	for _, step := range t.preToks {
		pieces = step.split(pieces)
	}
	seqIDs := []int64{}
	for _, piece := range pieces {
		if piece == "" {
			continue
		}
		if t.modelType == "WordPiece" {
			seqIDs = append(seqIDs, t.encodeWordPiece(piece)...)
		} else {
			seqIDs = append(seqIDs, t.encodeUnigram(piece)...)
		}
	}
	return t.applyTemplateAndTruncate(seqIDs, maxLength)
}

func (t *Tokenizer) applyTemplateAndTruncate(seqIDs []int64, maxLength int) []int64 {
	if len(t.template) == 0 {
		if len(seqIDs) > maxLength {
			return seqIDs[:maxLength]
		}
		return seqIDs
	}
	specialCount := 0
	for _, item := range t.template {
		if !item.isSequence {
			specialCount++
		}
	}
	budget := maxLength - specialCount
	if budget < 0 {
		budget = 0
	}
	if len(seqIDs) > budget {
		seqIDs = seqIDs[:budget]
	}
	out := make([]int64, 0, len(seqIDs)+specialCount)
	for _, item := range t.template {
		if item.isSequence {
			out = append(out, seqIDs...)
		} else {
			out = append(out, item.tokenID)
		}
	}
	if len(out) > maxLength {
		return out[:maxLength]
	}
	return out
}

// encodeUnigram segments one pre-tokenized piece using SentencePiece Viterbi dynamic programming
// with consecutive <unk> fusion.
func (t *Tokenizer) encodeUnigram(piece string) []int64 {
	n := len(piece)
	if n == 0 {
		return nil
	}
	bestScore := make([]float64, n+1)
	bestLen := make([]int, n+1)
	bestID := make([]int64, n+1)
	for i := 1; i <= n; i++ {
		bestScore[i] = math.Inf(-1)
	}
	for pos := 0; pos < n; {
		_, runeLen := utf8.DecodeRuneInString(piece[pos:])
		if runeLen <= 0 {
			runeLen = 1
		}
		if math.IsInf(bestScore[pos], -1) {
			pos += runeLen
			continue
		}
		matchedSingle := t.relaxUnigramFrom(piece, pos, runeLen, bestScore, bestLen, bestID)
		if !matchedSingle {
			cand := bestScore[pos] + t.unkScore
			if cand > bestScore[pos+runeLen] {
				bestScore[pos+runeLen] = cand
				bestLen[pos+runeLen] = runeLen
				bestID[pos+runeLen] = t.unkID
			}
		}
		pos += runeLen
	}
	return t.backtrackUnigram(n, bestLen, bestID)
}

func (t *Tokenizer) relaxUnigramFrom(piece string, pos, runeLen int, bestScore []float64, bestLen []int, bestID []int64) bool {
	matchedSingle := false
	// a piece is valid UTF-8, so in a valid text it can only end where a character starts
	whole := utf8.ValidString(piece[pos:])
	for end := pos + 1; end <= len(piece) && end-pos <= t.longest; end++ {
		if whole && end < len(piece) && !utf8.RuneStart(piece[end]) {
			continue
		}
		found, ok := t.pieces[piece[pos:end]]
		if !ok {
			continue
		}
		length := end - pos
		if length == runeLen {
			matchedSingle = true
		}
		cand := bestScore[pos] + found.score
		if cand > bestScore[end] {
			bestScore[end] = cand
			bestLen[end] = length
			bestID[end] = found.id
		}
	}
	return matchedSingle
}

func (t *Tokenizer) backtrackUnigram(n int, bestLen []int, bestID []int64) []int64 {
	reversed := []int64{}
	for pos := n; pos > 0; {
		step := bestLen[pos]
		if step <= 0 {
			reversed = append(reversed, t.unkID)
			break
		}
		reversed = append(reversed, bestID[pos])
		pos -= step
	}
	out := make([]int64, 0, len(reversed))
	for i := len(reversed) - 1; i >= 0; i-- {
		id := reversed[i]
		if id == t.unkID && len(out) > 0 && out[len(out)-1] == t.unkID {
			continue
		}
		out = append(out, id)
	}
	return out
}

// encodeWordPiece segments one word using greedy longest-match subword lookup.
func (t *Tokenizer) encodeWordPiece(word string) []int64 {
	if utf8.RuneCountInString(word) > t.wpMaxWord {
		return []int64{t.unkID}
	}
	runes := []rune(word)
	out := []int64{}
	for start := 0; start < len(runes); {
		end := len(runes)
		var matchedID int64
		matched := false
		for end > start {
			sub := string(runes[start:end])
			if start > 0 {
				sub = t.wpPrefix + sub
			}
			if id, ok := t.wpVocab[sub]; ok {
				matchedID = id
				matched = true
				break
			}
			end--
		}
		if !matched {
			return []int64{t.unkID}
		}
		out = append(out, matchedID)
		start = end
	}
	return out
}

// EncodeBatch encodes texts and pads all rows to the longest encoded sequence in the batch.
func (t *Tokenizer) EncodeBatch(texts []string, maxLength int) TokenBatch {
	batchSize := len(texts)
	if batchSize == 0 {
		return TokenBatch{}
	}
	rows := make([][]int64, batchSize)
	seqLen := 0
	for i, text := range texts {
		rows[i] = t.Encode(text, maxLength)
		if len(rows[i]) > seqLen {
			seqLen = len(rows[i])
		}
	}
	total := batchSize * seqLen
	inputIDs := make([]int64, total)
	mask := make([]int64, total)
	typeIDs := make([]int64, total)
	for i, row := range rows {
		offset := i * seqLen
		for j := 0; j < seqLen; j++ {
			if j < len(row) {
				inputIDs[offset+j] = row[j]
				mask[offset+j] = 1
			} else {
				inputIDs[offset+j] = t.padID
				mask[offset+j] = 0
			}
		}
	}
	return TokenBatch{
		InputIDs:      inputIDs,
		AttentionMask: mask,
		TokenTypeIDs:  typeIDs,
		BatchSize:     batchSize,
		SeqLen:        seqLen,
	}
}
