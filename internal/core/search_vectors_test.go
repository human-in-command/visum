package core

import (
	"encoding/hex"
	"errors"
	"math"
	"testing"
	"time"
)

func nearFloat(a, b, tolerance float64) bool { return math.Abs(a-b) <= tolerance }

func TestNormalizeVector(t *testing.T) {
	v := NormalizeVector([]float32{3, 4})
	if !nearFloat(DotProduct(v, v), 1, 1e-6) {
		t.Errorf("unit vector dot: got %v", DotProduct(v, v))
	}
	if !nearFloat(float64(v[0]), 0.6, 1e-6) || !nearFloat(float64(v[1]), 0.8, 1e-6) {
		t.Errorf("unit vector: got %v", v)
	}
	zero := NormalizeVector([]float32{0, 0})
	if len(zero) != 2 || zero[0] != 0 || zero[1] != 0 {
		t.Errorf("zero vector: got %v", zero)
	}
	a, b, c := NormalizeVector([]float32{1, 0}), NormalizeVector([]float32{1, 1}), NormalizeVector([]float32{0, 1})
	if !nearFloat(DotProduct(a, b), math.Sqrt(0.5), 1e-5) {
		t.Errorf("cosine: got %v", DotProduct(a, b))
	}
	if !nearFloat(DotProduct(a, c), 0, 1e-6) {
		t.Errorf("orthogonal cosine: got %v", DotProduct(a, c))
	}
}

func TestVectorBlobLittleEndian(t *testing.T) {
	want := "0000803f000020c0cdcccc3d"
	if got := hex.EncodeToString(EncodeVector([]float32{1, -2.5, 0.1})); got != want {
		t.Errorf("encode: got %s want %s", got, want)
	}
	v := NormalizeVector([]float32{1, 2, 3})
	round, err := DecodeVector(EncodeVector(v))
	if err != nil {
		t.Fatal(err)
	}
	if len(round) != 3 {
		t.Fatalf("round trip: got %v", round)
	}
	for i := range v {
		if round[i] != v[i] {
			t.Errorf("round trip[%d]: got %v want %v", i, round[i], v[i])
		}
	}
	if len(EncodeVector(v)) != 12 {
		t.Errorf("blob length: got %d", len(EncodeVector(v)))
	}
	if _, err := DecodeVector([]byte{1, 2, 3}); !errors.Is(err, ErrInvalidVector) {
		t.Errorf("odd blob: err %v", err)
	}
}

func TestCosineScoresAndBestPassage(t *testing.T) {
	blob := func(values ...float32) []byte { return EncodeVector(NormalizeVector(values)) }
	q := NormalizeVector([]float32{1, 0})
	keys := SearchKey{Table: "a", ID: 1}
	rows := []VectorRow{
		{Key: keys, Rank: SearchHeadRank, Vector: blob(0, 1)},
		{Key: keys, Rank: 0, Vector: blob(1, 1)},
		{Key: keys, Rank: 1, Vector: blob(1, 0)},
		{Key: SearchKey{Table: "b", ID: 2}, Rank: SearchHeadRank, Vector: blob(1, 0.1)},
	}
	sens, err := CosineScores(q, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(sens[keys]) != 3 {
		t.Fatalf("scores of a: got %v", sens[keys])
	}
	if !nearFloat(sens[keys][1], 1, 1e-5) {
		t.Errorf("best passage cosine: got %v", sens[keys][1])
	}
	note, rank, hasRank := ScoreObject(sens[keys], map[int]string{}, NewWeightedWords(nil, false),
		CosineScale{Low: 0, High: 1})
	if !nearFloat(note, 1, 1e-5) || !hasRank || rank != 1 {
		t.Errorf("best passage: note %v rank %d has %v", note, rank, hasRank)
	}
	best := map[SearchKey]float64{}
	for key, perRank := range sens {
		top := math.Inf(-1)
		for _, score := range perRank {
			if score > top {
				top = score
			}
		}
		best[key] = top
	}
	ordered := OrderScores(best, 2, nil)
	if len(ordered) != 2 || ordered[0].Key.Table != "a" || ordered[1].Key.Table != "b" {
		t.Fatalf("order: got %v", ordered)
	}
	demoted := OrderScores(best, 1, func(key SearchKey) float64 {
		if key.Table == "a" {
			return 0.5
		}
		return 1
	})
	if len(demoted) != 1 || demoted[0].Key.Table != "b" {
		t.Fatalf("demoted order: got %v", demoted)
	}
}

func TestScoreObjectWordsAndScale(t *testing.T) {
	weights := WordWeights(map[string]int64{"atelier": 400, "quebec": 3, "venir": 900}, 7000)
	words := NewWeightedWords(weights, false)
	scale := ScaleOfCosines([]float64{0.80, 0.81, 0.815, 0.82, 0.825, 0.83, 0.88})
	if !nearFloat(scale.Low, 0.82, 1e-12) || !nearFloat(scale.High, 0.88, 1e-12) {
		t.Fatalf("scale: got %v", scale)
	}
	excellent, _, _ := ScoreObject(map[int]float64{0: 0.88},
		map[int]string{0: "no word of the question"}, words, scale)
	for cosine, text := range map[float64]string{
		0.82: "je vais venir aux ateliers",
		0.83: "venir",
		0.80: "Quebec",
	} {
		other, _, _ := ScoreObject(map[int]float64{0: cosine}, map[int]string{0: text}, words, scale)
		if !(excellent > other) {
			t.Errorf("excellent %v does not beat %v on %q", excellent, other, text)
		}
	}
	texts := map[int]string{SearchHeadRank: "Québec venir atelier", 0: "venir", 1: "Québec"} //nolint:misspell // case shared with Python
	note, rank, hasRank := ScoreObject(
		map[int]float64{SearchHeadRank: 0.8, 0: 0.8, 1: 0.8}, texts, words,
		CosineScale{Low: 0.8, High: 0.9})
	if !hasRank || rank != 1 {
		t.Errorf("words of one passage: rank %d has %v", rank, hasRank)
	}
	if !(note < WordWeightTogether) {
		t.Errorf("passage note: got %v", note)
	}
	headOnly, _, _ := ScoreObject(map[int]float64{SearchHeadRank: 0.8},
		map[int]string{SearchHeadRank: texts[SearchHeadRank]}, words, CosineScale{Low: 0.8, High: 0.9})
	if !nearFloat(headOnly, WordWeightTogether, 1e-9) {
		t.Errorf("head only note: got %v", headOnly)
	}
	lexicalOnly, _, _ := ScoreObject(map[int]float64{},
		map[int]string{SearchHeadRank: "Québec"}, words, ScaleOfCosines(nil)) //nolint:misspell // case shared with Python
	if !(lexicalOnly > 0) {
		t.Errorf("words alone note: got %v", lexicalOnly)
	}
	if got := AtCosineScale(0.5, ScaleOfCosines(nil)); !nearFloat(got, 0.5, 1e-12) {
		t.Errorf("at empty scale: got %v", got)
	}
	if got := AtCosineScale(0.5, CosineScale{Low: 0.7, High: 0.7}); got != 0 {
		t.Errorf("flat scale: got %v", got)
	}
}

func TestModelPrefix(t *testing.T) {
	if prefix, err := ModelPrefix("multilingual-e5-small", EmbedDocument); err != nil || prefix != "passage: " {
		t.Errorf("e5 document prefix: %q %v", prefix, err)
	}
	if prefix, err := ModelPrefix("multilingual-e5-small", EmbedQuery); err != nil || prefix != "query: " {
		t.Errorf("e5 query prefix: %q %v", prefix, err)
	}
	if prefix, err := ModelPrefix("paraphrase-multilingual-MiniLM-L12-v2", EmbedQuery); err != nil || prefix != "" {
		t.Errorf("MiniLM prefix: %q %v", prefix, err)
	}
	if _, err := ModelPrefix("multilingual-e5-small", EmbedKind("other")); !errors.Is(err, ErrUnknownEmbedKind) {
		t.Errorf("unknown kind: err %v", err)
	}
	if _, ok := SearchModelByName("no-such-model"); ok {
		t.Error("unknown model known")
	}
	if prefix, err := ModelPrefix("no-such-model", EmbedQuery); err != nil || prefix != "" {
		t.Errorf("unknown model prefix: %q %v", prefix, err)
	}
}

func TestFlaggedCoverageAccounts(t *testing.T) {
	at := func(text string) *time.Time {
		parsed, err := time.Parse("2006-01-02T15:04:05Z", text)
		if err != nil {
			t.Fatal(err)
		}
		return &parsed
	}
	covered := func(account, since string) CoverageAccount {
		return CoverageAccount{Account: account, Provider: "fixture", CoveredSince: at(since)}
	}
	accounts := []CoverageAccount{
		covered("old", "2026-01-10T00:00:00Z"),
		covered("exact", "2026-06-01T00:00:00Z"),
		covered("newer", "2026-06-02T00:00:00Z"),
		{Account: "empty", Provider: "fixture"},
	}
	flagged := FlaggedCoverageAccounts(accounts, at("2026-06-01T00:00:00Z"), at("2026-12-08T12:00:00Z"), 90)
	if len(flagged) != 1 || flagged[0].Account != "newer" {
		t.Fatalf("with since: got %v", flagged)
	}
	recent := []CoverageAccount{
		covered("long_history", "2025-12-01T00:00:00Z"),
		covered("exact_boundary", "2026-09-09T12:00:00Z"),
		covered("recent", "2026-11-15T09:00:00Z"),
		{Account: "empty", Provider: "fixture"},
	}
	flagged = FlaggedCoverageAccounts(recent, nil, at("2026-12-08T12:00:00Z"), 90)
	if len(flagged) != 1 || flagged[0].Account != "recent" {
		t.Fatalf("recent window: got %v", flagged)
	}
	flagged = FlaggedCoverageAccounts(recent, nil, at("2026-12-08T12:00:00Z"), 10)
	if len(flagged) != 0 {
		t.Fatalf("narrow window: got %v", flagged)
	}
	flagged = FlaggedCoverageAccounts(recent, nil, nil, 30)
	if len(flagged) != 0 {
		t.Fatalf("no now: got %v", flagged)
	}
}

func syntheticVector(dim int, phase float64) []float32 {
	out := make([]float32, dim)
	for i := range out {
		out[i] = float32(math.Sin(float64(i+1)*0.173+phase) * math.Cos(float64(i+1)*0.071-phase))
	}
	return out
}

func TestDotProductBytesParity(t *testing.T) {
	q384 := NormalizeVector(syntheticVector(384, 0.25))
	v384 := NormalizeVector(syntheticVector(384, -1.1))
	v512 := syntheticVector(512, 0.9)
	v128 := syntheticVector(128, -0.4)
	negZero := float32(math.Copysign(0, -1))
	qNaN := math.Float32frombits(0x7fc00123)

	cases := []struct {
		name  string
		query []float32
		raw   []byte
	}{
		{name: "both_nil", query: nil, raw: nil},
		{name: "both_empty", query: []float32{}, raw: []byte{}},
		{name: "query_empty", query: []float32{}, raw: EncodeVector([]float32{1, -2, 3})},
		{name: "raw_empty", query: []float32{1, -2, 3}, raw: []byte{}},
		{name: "dim384_normalized", query: q384, raw: EncodeVector(v384)},
		{name: "dim384_unnormalized", query: syntheticVector(384, 2.3), raw: EncodeVector(syntheticVector(384, -3.7))},
		{name: "query_shorter_384_vs_512", query: q384, raw: EncodeVector(v512)},
		{name: "query_longer_384_vs_128", query: q384, raw: EncodeVector(v128)},
		{name: "query_shorter_small", query: []float32{1.5, -2.25}, raw: EncodeVector([]float32{-3.5, 4.0, 99.0, float32(math.NaN())})},
		{name: "query_longer_small", query: []float32{1.5, -2.25, 99.0, float32(math.NaN())}, raw: EncodeVector([]float32{-3.5, 4.0})},
		{name: "negative_values", query: []float32{-1.25, -3.5, -0.125, -1e-20}, raw: EncodeVector([]float32{2.5, -0.75, 8.0, -1e-20})},
		{name: "signed_zero", query: []float32{negZero, 0}, raw: EncodeVector([]float32{0, negZero})},
		{name: "nan_in_raw", query: []float32{1, 2, 3}, raw: EncodeVector([]float32{1, float32(math.NaN()), 3})},
		{name: "nan_payload_in_raw", query: []float32{1, 2}, raw: EncodeVector([]float32{qNaN, 1})},
		{name: "nan_in_query", query: []float32{1, float32(math.NaN()), 3}, raw: EncodeVector([]float32{1, 2, 3})},
		{name: "inf_values", query: []float32{float32(math.Inf(1)), -1}, raw: EncodeVector([]float32{2, float32(math.Inf(-1))})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decoded, err := DecodeVector(tc.raw)
			if err != nil {
				t.Fatalf("DecodeVector: %v", err)
			}
			want := DotProduct(tc.query, decoded)
			got, err := DotProductBytes(tc.query, tc.raw)
			if err != nil {
				t.Fatalf("DotProductBytes: %v", err)
			}
			if math.Float64bits(got) != math.Float64bits(want) {
				t.Errorf("got %v (0x%016x), want %v (0x%016x)", got, math.Float64bits(got), want, math.Float64bits(want))
			}
		})
	}
}

func TestDotProductBytesInvalidLength(t *testing.T) {
	query := NormalizeVector(syntheticVector(384, 0.1))
	for _, length := range []int{1, 2, 3, 5, 7, 384*4 + 1, 384*4 + 3} {
		raw := make([]byte, length)
		if _, err := DotProductBytes(query, raw); !errors.Is(err, ErrInvalidVector) {
			t.Errorf("length %d with query: got err %v, want ErrInvalidVector", length, err)
		}
		if _, err := DotProductBytes(nil, raw); !errors.Is(err, ErrInvalidVector) {
			t.Errorf("length %d with nil query: got err %v, want ErrInvalidVector", length, err)
		}
	}
}

var benchmarkDotProductBytesSink float64

func BenchmarkDotProductBytes(b *testing.B) {
	query := NormalizeVector(syntheticVector(384, 0.25))
	raw := EncodeVector(NormalizeVector(syntheticVector(384, -1.1)))
	b.ReportAllocs()
	b.ResetTimer()
	var total float64
	for i := 0; i < b.N; i++ {
		score, err := DotProductBytes(query, raw)
		if err != nil {
			b.Fatal(err)
		}
		total += score
	}
	benchmarkDotProductBytesSink = total
}
