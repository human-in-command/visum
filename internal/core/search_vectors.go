// The vector rules of the search (ported from the vector part of `assistant/noyau/recherche.py` and the
// protocol of `assistant/embeddings.py`): little-endian float32 BLOB encoding byte-for-byte compatible with
// the Python store, L2 normalization, cosine by dot product of normalized vectors, the scale a question
// gives its cosines, the fusion of scores into one rank, and the injectable embedder port. Pure: no model
// is loaded here, an Embedder implementation belongs to another layer.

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

// SearchHeadRank is the rank of the head vector of an object, against 0 and above for its passages.
const SearchHeadRank = -1

// WordWeightTogether is what all the words of a question are worth together, against the best scaled
// cosine of 1 (`POIDS_MOTS`).
const WordWeightTogether = 1.0

// AutomatedFactor demotes an automated sender in the fusion (`FACTEUR_AUTOMATE`).
const AutomatedFactor = 0.5

// The failures of the embedder port: an absent engine and a failed one are told apart, so a search can
// degrade to the lexical answer and say why, never failing for the model alone.
var (
	// ErrUnknownEmbedKind refuses a kind outside document and query.
	ErrUnknownEmbedKind = errors.New("unknown embed kind")
	// ErrInvalidVector refuses a BLOB whose length is not a whole number of float32 values.
	ErrInvalidVector = errors.New("invalid vector bytes")
	// ErrEmbedderUnavailable answers an engine that is not installed or not configured.
	ErrEmbedderUnavailable = errors.New("embedder unavailable")
	// ErrEmbedderFailed answers an engine that did not answer as expected.
	ErrEmbedderFailed = errors.New("embedder failed")
)

// SearchKey identifies one searchable object: its internal table name (shared with Python) and its id.
type SearchKey struct {
	Table string `json:"table"`
	ID    int64  `json:"id"`
}

// EmbedKind is what a text is embedded as: a document to index, or the query of a search.
type EmbedKind string

// The two kinds an embedder knows, by the names the Python engine takes.
const (
	EmbedDocument EmbedKind = "document"
	EmbedQuery    EmbedKind = "query"
)

// Embedder embeds texts into normalized float32 vectors. An implementation prefixes each text with the
// task prefix of its model and answers one vector per text, in order. It is the only way the search
// reaches a model: the pure rules never load one.
type Embedder interface {
	Embed(ctx context.Context, texts []string, kind EmbedKind) ([][]float32, error)
}

// SearchModel is one known embedding model: its repository, its vector dimension, and the task prefixes
// e5-style models demand (`MODELES`).
type SearchModel struct {
	Name           string `json:"name"`
	Repository     string `json:"repository"`
	Dimension      int    `json:"dim"`
	QueryPrefix    string `json:"query_prefix"`
	DocumentPrefix string `json:"document_prefix"`
}

// DefaultSearchModel is the model of a configuration that names none (`MODELE_DEFAUT`).
const DefaultSearchModel = "multilingual-e5-small"

// knownSearchModels is the catalog of the reference (`MODELES`).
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

// SearchModelByName answers a known model by its name, false when the catalog does not hold it: an
// unknown model prefixes nothing, as the reference does.
func SearchModelByName(name string) (SearchModel, bool) {
	model, ok := knownSearchModels[name]
	return model, ok
}

// ModelPrefix is the task prefix of a model for a kind (`prefixe`): "" for a model that takes none, and an
// error for a kind outside document and query.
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

// NormalizeVector is the L2-normalized copy of a vector as float32 values (`normaliser`): the zero vector
// stays zero.
func NormalizeVector(vector []float32) []float32 {
	values := make([]float64, len(vector))
	for i, value := range vector {
		values[i] = float64(value)
	}
	return NormalizeVector64(values)
}

// NormalizeVector64 is NormalizeVector for values still in float64, as a JSON answer carries them: the
// division is done in float64 and cast once, as the Python array of float32 does.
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

// EncodeVector is the little-endian float32 BLOB of a vector (`vers_octets`), byte-for-byte the bytes the
// Python store holds in SQLite.
func EncodeVector(vector []float32) []byte {
	out := make([]byte, 4*len(vector))
	for i, value := range vector {
		binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(value))
	}
	return out
}

// DecodeVector reads a little-endian float32 BLOB back into values (`depuis_octets`), refusing a length
// that is not a whole number of values.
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

// DotProduct is the scalar product of two vectors over their shared length (`produit_scalaire`, the cosine
// of two normalized vectors). The reference refuses mismatched lengths; here the shorter length bounds
// the sum, so a stray row degrades instead of failing the search.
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

// VectorRow is one stored vector: the object it speaks for, its rank (SearchHeadRank for the head), and
// its BLOB bytes.
type VectorRow struct {
	Key    SearchKey
	Rank   int
	Vector []byte
}

// CosineScores is how close each vector row is to the query (`cosinus`): per object, per rank, the dot
// product of the query with the decoded row. A row whose bytes are not a whole vector refuses the set.
func CosineScores(query []float32, rows []VectorRow) (map[SearchKey]map[int]float64, error) {
	out := make(map[SearchKey]map[int]float64, len(rows))
	for _, row := range rows {
		vector, err := DecodeVector(row.Vector)
		if err != nil {
			return nil, fmt.Errorf("decode the vector of %s %d: %w", row.Key.Table, row.Key.ID, err)
		}
		scores := out[row.Key]
		if scores == nil {
			scores = map[int]float64{}
			out[row.Key] = scores
		}
		scores[row.Rank] = DotProduct(query, vector)
	}
	return out, nil
}

// CosineScale is the (low, high) a question gives its cosines: its median and its best (`echelle`).
type CosineScale struct {
	Low  float64
	High float64
}

// ScaleOfCosines answers the scale of a set of cosines: (0, 1) with none, else the median and the best.
// A model keeps its cosines in a narrow band, so a cosine means something only next to the others.
func ScaleOfCosines(values []float64) CosineScale {
	if len(values) == 0 {
		return CosineScale{Low: 0, High: 1}
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	return CosineScale{Low: sorted[len(sorted)/2], High: sorted[len(sorted)-1]}
}

// AtCosineScale brings a cosine between 0 (the scale low, or less) and 1 (its high) (`a_l_echelle`).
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

// ScoredKey is one key with the effective score the fusion ranked it by.
type ScoredKey struct {
	Key   SearchKey
	Score float64
}

// searchTypeOrder is the order the reference loads its documents in (`documents`): on an
// equal score the heap rank keeps that loading order, people first, messages last.
var searchTypeOrder = []string{"personne", "sujet", "dossier", "rule", "note", "journal", "proposition", "evenement", "message"} //nolint:misspell // stored table names, shared with Python

// searchTypeRank is the loading rank of one table, unknown tables last in name order.
func searchTypeRank(table string) int {
	for rank, candidate := range searchTypeOrder {
		if candidate == table {
			return rank
		}
	}
	return len(searchTypeOrder)
}

// OrderScores ranks keys by their score, best first, at most limit of them, the factor of each key
// applied before the rank (`ordonner`). A factor may be nil (every key counts 1). Ties keep the
// reference loading order of the tables, then the id, so the rank is reproducible; a negative
// limit keeps every key.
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

// ScoreObject is the score of one object and the rank of its best passage (`noter`): its best passage by
// what it means (its cosine brought to the scale of the question) plus the share of the question words the
// passage holds. cosines maps a rank (SearchHeadRank for the head) to its cosine, texts the same ranks to
// their text; a passage without a cosine of its own borrows the head one. The words of a head count only
// when the object has no passage. The returned rank is SearchHeadRank with hasRank false when no passage
// rank stands.
func ScoreObject(cosines map[int]float64, texts map[int]string, words *WeightedWords, scale CosineScale) (float64, int, bool) {
	notes := map[int]float64{}
	hasPassage := false
	for rank := range cosines {
		if rank != SearchHeadRank {
			hasPassage = true
		}
	}
	for rank := range texts {
		if rank != SearchHeadRank {
			hasPassage = true
		}
	}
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
	if len(notes) == 0 {
		return 0, SearchHeadRank, false
	}
	best := math.Inf(-1)
	for _, note := range notes {
		if note > best {
			best = note
		}
	}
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
	return best, bestRank, hasRank
}

// CoverageAccount is one account with the instant its oldest stored message dates from (`couvert_depuis` of
// the reference, as an instant here; a nil one means no message is stored).
type CoverageAccount struct {
	Account      string     `json:"account"`
	Provider     string     `json:"provider,omitempty"`
	CoveredSince *time.Time `json:"covered_since,omitempty"`
}

// FlaggedCoverageAccounts is the accounts whose local coverage may be incomplete for a search
// (`couverture_recherche`), in the given order: with a since bound, every account covered from after it;
// without one and with a now, every account covered from within the recent window. An account with no
// stored message is never flagged.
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
