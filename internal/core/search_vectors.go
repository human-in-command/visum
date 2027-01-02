package core

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// Rank of an object's head vector; passages hold 0 and above.
const SearchHeadRank = -1

const WordWeightTogether = 1.0

const AutomatedFactor = 0.5

// Absent and failed engines are told apart: a search degrades to the lexical answer, never failing for the model alone.
var (
	ErrUnknownEmbedKind    = errors.New("unknown embed kind")
	ErrInvalidVector       = errors.New("invalid vector bytes")
	ErrEmbedderUnavailable = errors.New("embedder unavailable")
	ErrEmbedderFailed      = errors.New("embedder failed")
)

type SearchKey struct {
	Table string `json:"table"`
	ID    int64  `json:"id"`
}

type EmbedKind string

const (
	EmbedDocument EmbedKind = "document"
	EmbedQuery    EmbedKind = "query"
)

type Embedder interface {
	Embed(ctx context.Context, texts []string, kind EmbedKind) ([][]float32, error)
}

type SearchModel struct {
	Name           string `json:"name"`
	Repository     string `json:"repository"`
	Dimension      int    `json:"dim"`
	QueryPrefix    string `json:"query_prefix"`
	DocumentPrefix string `json:"document_prefix"`
}

const DefaultSearchModel = "multilingual-e5-small"

var knownSearchModels = map[string]SearchModel{
	"multilingual-e5-small": {
		Name: "multilingual-e5-small", Repository: "Xenova/multilingual-e5-small", Dimension: 384,
		QueryPrefix: "query: ", DocumentPrefix: "passage: ",
	},
	"paraphrase-multilingual-MiniLM-L12-v2": {
		Name: "paraphrase-multilingual-MiniLM-L12-v2", Repository: "Xenova/paraphrase-multilingual-MiniLM-L12-v2",
		Dimension: 384, QueryPrefix: "", DocumentPrefix: "",
	},
}

func SearchModelByName(name string) (SearchModel, bool) {
	model, ok := knownSearchModels[name]
	return model, ok
}

// "" for a model that takes no prefix.
func ModelPrefix(model string, kind EmbedKind) (string, error) {
	known, _ := SearchModelByName(model)
	switch kind {
	case EmbedDocument:
		return known.DocumentPrefix, nil
	case EmbedQuery:
		return known.QueryPrefix, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnknownEmbedKind, string(kind))
	}
}

// A zero vector stays zero.
func NormalizeVector(vector []float32) []float32 {
	values := make([]float64, len(vector))
	for i, value := range vector {
		values[i] = float64(value)
	}
	return NormalizeVector64(values)
}

func NormalizeVector64(vector []float64) []float32 {
	var sum float64
	for _, value := range vector {
		sum += value * value
	}
	norm := math.Sqrt(sum)
	out := make([]float32, len(vector))
	if norm == 0 {
		for i, value := range vector {
			out[i] = float32(value)
		}
		return out
	}
	for i, value := range vector {
		out[i] = float32(value / norm)
	}
	return out
}

// Little-endian float32 BLOB, byte-for-byte as the Python store holds it.
func EncodeVector(vector []float32) []byte {
	out := make([]byte, 4*len(vector))
	for i, value := range vector {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(value))
	}
	return out
}

func DecodeVector(data []byte) ([]float32, error) {
	if len(data)%4 != 0 {
		return nil, fmt.Errorf("%w: %d bytes", ErrInvalidVector, len(data))
	}
	out := make([]float32, len(data)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[4*i:]))
	}
	return out, nil
}

// Mismatched lengths: the shorter one bounds the sum, so a stray row degrades instead of failing the search.
func DotProduct(a, b []float32) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var sum float64
	for i := 0; i < n; i++ {
		sum += float64(a[i]) * float64(b[i])
	}
	return sum
}

func DotProductBytes(query []float32, raw []byte) (float64, error) {
	if len(raw)%4 != 0 {
		return 0, fmt.Errorf("%w: %d bytes", ErrInvalidVector, len(raw))
	}
	n := len(query)
	if count := len(raw) / 4; count < n {
		n = count
	}
	if n == 0 {
		return 0, nil
	}
	raw = raw[:4*n]
	var sum float64
	for _, q := range query[:n] {
		value := math.Float32frombits(binary.LittleEndian.Uint32(raw))
		raw = raw[4:]
		sum += float64(q) * float64(value)
	}
	return sum, nil
}

type VectorRow struct {
	Key    SearchKey
	Rank   int
	Vector []byte
}

func CosineScores(query []float32, rows []VectorRow) (map[SearchKey]map[int]float64, error) {
	out := make(map[SearchKey]map[int]float64, len(rows))
	for _, row := range rows {
		score, err := DotProductBytes(query, row.Vector)
		if err != nil {
			return nil, fmt.Errorf("decode the vector of %s %d: %w", row.Key.Table, row.Key.ID, err)
		}
		scores := out[row.Key]
		if scores == nil {
			scores = map[int]float64{}
			out[row.Key] = scores
		}
		scores[row.Rank] = score
	}
	return out, nil
}

type CosineScale struct {
	Low  float64
	High float64
}

// (0, 1) when there are none, else the median and the best.
func ScaleOfCosines(values []float64) CosineScale {
	if len(values) == 0 {
		return CosineScale{Low: 0, High: 1}
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	return CosineScale{Low: sorted[len(sorted)/2], High: sorted[len(sorted)-1]}
}

func AtCosineScale(cosine float64, scale CosineScale) float64 {
	if scale.High <= scale.Low {
		return 0
	}
	value := (cosine - scale.Low) / (scale.High - scale.Low)
	if value < 0 {
		return 0
	}
	return value
}

type ScoredKey struct {
	Key   SearchKey
	Score float64
}

var searchTypeOrder = []string{"personne", "sujet", "dossier", "rule", "note", "journal", "proposition", "evenement", "message"} //nolint:misspell // stored table names, shared with Python

func searchTypeRank(table string) int {
	for rank, candidate := range searchTypeOrder {
		if candidate == table {
			return rank
		}
	}
	return len(searchTypeOrder)
}

// A nil factor counts every key as 1; a negative limit keeps every key.
func OrderScores(scores map[SearchKey]float64, limit int, factor func(SearchKey) float64) []ScoredKey {
	ranked := make([]ScoredKey, 0, len(scores))
	for key, score := range scores {
		if factor != nil {
			score *= factor(key)
		}
		ranked = append(ranked, ScoredKey{Key: key, Score: score})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		if ri, rj := searchTypeRank(ranked[i].Key.Table), searchTypeRank(ranked[j].Key.Table); ri != rj {
			return ri < rj
		}
		if ranked[i].Key.Table != ranked[j].Key.Table {
			return ranked[i].Key.Table < ranked[j].Key.Table
		}
		return ranked[i].Key.ID < ranked[j].Key.ID
	})
	if limit < 0 || limit > len(ranked) {
		limit = len(ranked)
	}
	return ranked[:limit]
}

// hasRank is false when no passage rank stands.
func ScoreObject(cosines map[int]float64, texts map[int]string, words *WeightedWords, scale CosineScale) (float64, int, bool) {
	notes := passageNotes(cosines, texts, words, scale)
	if len(notes) == 0 {
		return 0, SearchHeadRank, false
	}
	best := math.Inf(-1)
	for _, note := range notes {
		if note > best {
			best = note
		}
	}
	bestRank, hasRank := bestPassageRank(notes)
	return best, bestRank, hasRank
}

func passageNotes(cosines map[int]float64, texts map[int]string, words *WeightedWords, scale CosineScale) map[int]float64 {
	notes := map[int]float64{}
	hasPassage := hasPassageRank(cosines) || hasPassageRank(texts)
	collect := func(rank int) {
		cosine, ok := cosines[rank]
		if !ok {
			cosine, ok = cosines[SearchHeadRank]
		}
		sense := 0.0
		if ok {
			sense = AtCosineScale(cosine, scale)
		}
		note := sense
		if rank != SearchHeadRank || !hasPassage {
			note += WordWeightTogether * words.Part(texts[rank])
		}
		notes[rank] = note
	}
	for rank := range cosines {
		collect(rank)
	}
	for rank := range texts {
		if _, seen := cosines[rank]; !seen {
			collect(rank)
		}
	}
	return notes
}

func hasPassageRank[T any](byRank map[int]T) bool {
	for rank := range byRank {
		if rank != SearchHeadRank {
			return true
		}
	}
	return false
}

func bestPassageRank(notes map[int]float64) (int, bool) {
	bestRank := SearchHeadRank
	hasRank := false
	for rank, note := range notes {
		if rank == SearchHeadRank {
			continue
		}
		if !hasRank || note > notes[bestRank] || (note == notes[bestRank] && rank < bestRank) {
			bestRank = rank
			hasRank = true
		}
	}
	return bestRank, hasRank
}

// A nil instant means no message is stored.
type CoverageAccount struct {
	Account      string     `json:"account"`
	Provider     string     `json:"provider,omitempty"`
	CoveredSince *time.Time `json:"covered_since,omitempty"`
}

func FlaggedCoverageAccounts(accounts []CoverageAccount, since, now *time.Time, recentDays int) []CoverageAccount {
	var threshold time.Time
	hasThreshold := false
	if since == nil && now != nil {
		threshold = now.AddDate(0, 0, -recentDays)
		hasThreshold = true
	}
	var out []CoverageAccount
	for _, account := range accounts {
		if account.CoveredSince == nil {
			continue
		}
		flagged := false
		if since != nil {
			flagged = account.CoveredSince.After(*since)
		} else if hasThreshold {
			flagged = account.CoveredSince.After(threshold)
		}
		if flagged {
			out = append(out, account)
		}
	}
	return out
}
