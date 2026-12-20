// Pure offline unit tests of the native Go ONNX embedder adapter: task prefixes (`query: ` /
// `passage: `), tokenization, masked mean pooling + L2 unit normalization, cosine similarity
// ordering, missing-file checks, and failure wrapping — using an injectable fake Runner with zero
// native library or model load.
package onnx

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const testTokenizerJSON = `{
  "added_tokens": [
    {"id": 0, "content": "<s>", "special": true},
    {"id": 1, "content": "<pad>", "special": true},
    {"id": 2, "content": "</s>", "special": true},
    {"id": 3, "content": "<unk>", "special": true}
  ],
  "pre_tokenizer": {"type": "Metaspace", "replacement": "▁", "add_prefix_space": true},
  "post_processor": {
    "type": "TemplateProcessing",
    "single": [
      {"SpecialToken": {"id": "<s>"}},
      {"Sequence": {"id": "A"}},
      {"SpecialToken": {"id": "</s>"}}
    ],
    "special_tokens": {
      "<s>": {"id": "<s>", "ids": [0]},
      "</s>": {"id": "</s>", "ids": [2]}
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
      ["▁query", -1.0],
      ["▁passage", -1.0],
      [":", -2.0],
      ["▁alpha", -1.0],
      ["▁beta", -1.0]
    ]
  }
}`

type fakeRunner struct {
	dim        int
	err        error
	closed     bool
	lastIDs    []int64
	lastMask   []int64
	lastBatch  int
	lastSeqLen int
	hiddenByID map[int64][]float32
}

func (f *fakeRunner) Run(inputIDs, attentionMask, _ []int64, batchSize, seqLen int) ([]float32, int, error) {
	f.lastIDs = append([]int64(nil), inputIDs...)
	f.lastMask = append([]int64(nil), attentionMask...)
	f.lastBatch = batchSize
	f.lastSeqLen = seqLen
	if f.err != nil {
		return nil, 0, f.err
	}
	out := make([]float32, batchSize*seqLen*f.dim)
	for i, id := range inputIDs {
		vec := f.hiddenByID[id]
		if len(vec) == f.dim {
			copy(out[i*f.dim:(i+1)*f.dim], vec)
		}
	}
	return out, f.dim, nil
}

func (f *fakeRunner) Dimension() int { return f.dim }

func (f *fakeRunner) Close() error {
	f.closed = true
	return nil
}

func TestEmbedderPrefixesPoolingAndCosineOrdering(t *testing.T) {
	tok, err := core.ParseTokenizerJSON([]byte(testTokenizerJSON))
	if err != nil {
		t.Fatalf("parse tokenizer: %v", err)
	}
	runner := &fakeRunner{
		dim: 4,
		hiddenByID: map[int64][]float32{
			5: {0, 0, 0, 0}, // ▁query
			6: {0, 0, 0, 0}, // ▁passage
			8: {4, 0, 0, 0}, // ▁alpha
			9: {0, 4, 0, 0}, // ▁beta
		},
	}
	emb := NewEmbedderWithRunner(core.DefaultSearchModel, tok, runner)
	defer func() { _ = emb.Close() }()

	if emb.Dimension() != 4 {
		t.Fatalf("dimension: got %d want 4", emb.Dimension())
	}
	qVecs, err := emb.Embed(context.Background(), []string{"alpha"}, core.EmbedQuery)
	if err != nil {
		t.Fatalf("embed query: %v", err)
	}
	// Verify "query: " prefix produced token id 5 (▁query) in input_ids.
	foundQueryPrefix := false
	for _, id := range runner.lastIDs {
		if id == 5 {
			foundQueryPrefix = true
		}
	}
	if !foundQueryPrefix {
		t.Errorf("expected query prefix token id 5 in %v", runner.lastIDs)
	}

	dVecs, err := emb.Embed(context.Background(), []string{"alpha", "beta"}, core.EmbedDocument)
	if err != nil {
		t.Fatalf("embed docs: %v", err)
	}
	foundPassagePrefix := false
	for _, id := range runner.lastIDs {
		if id == 6 {
			foundPassagePrefix = true
		}
	}
	if !foundPassagePrefix {
		t.Errorf("expected passage prefix token id 6 in %v", runner.lastIDs)
	}
	// Unit norm check and cosine ordering: query("alpha") closer to passage("alpha") than passage("beta").
	norm := math.Sqrt(core.DotProduct(qVecs[0], qVecs[0]))
	if math.Abs(norm-1.0) > 1e-5 {
		t.Errorf("query vector norm: got %f want 1.0", norm)
	}
	simAlpha := core.DotProduct(qVecs[0], dVecs[0])
	simBeta := core.DotProduct(qVecs[0], dVecs[1])
	if simAlpha <= simBeta || simAlpha < 0.99 {
		t.Errorf("cosine ordering: alpha=%f beta=%f", simAlpha, simBeta)
	}
}

func TestEmbedderEmptyBatchAndRunnerFailure(t *testing.T) {
	tok, err := core.ParseTokenizerJSON([]byte(testTokenizerJSON))
	if err != nil {
		t.Fatalf("parse tokenizer: %v", err)
	}
	runner := &fakeRunner{dim: 4, err: errors.New("synthetic ort failure")}
	emb := NewEmbedderWithRunner(core.DefaultSearchModel, tok, runner)

	empty, err := emb.Embed(context.Background(), nil, core.EmbedQuery)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty batch: vecs=%v err=%v", empty, err)
	}
	if _, err := emb.Embed(context.Background(), []string{"alpha"}, core.EmbedQuery); !errors.Is(err, core.ErrEmbedderFailed) {
		t.Errorf("runner failure: err=%v want ErrEmbedderFailed", err)
	}
	if err := emb.Close(); err != nil || !runner.closed {
		t.Errorf("close: err=%v closed=%v", err, runner.closed)
	}
}

func TestMissingFilesAndInspectInstallation(t *testing.T) {
	dir := t.TempDir()
	s := Settings{
		RuntimeDir: filepath.Join(dir, "onnxruntime"),
		ModelDir:   filepath.Join(dir, "modeles", core.DefaultSearchModel),
		Model:      core.DefaultSearchModel,
		GOOS:       "linux",
		GOARCH:     "amd64",
	}
	if missing := MissingFiles(s); len(missing) != 3 {
		t.Fatalf("expected 3 missing files, got %v", missing)
	}
	if _, err := NewEmbedder(s); !errors.Is(err, core.ErrEmbedderUnavailable) {
		t.Errorf("unavailable embedder: err=%v", err)
	}
	for _, p := range []string{s.LibraryPath(), s.ModelPath(), s.TokenizerPath()} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.RuntimeDir, "version.txt"), []byte("1.32.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status := InspectInstallation(s)
	if !status.Installed || len(status.Missing) != 0 || status.RuntimeVersion != "1.32.0" {
		t.Errorf("installed status: %+v", status)
	}
}

func TestClampOrtThreads(t *testing.T) {
	if got := clampOrtThreads(-5); got != 1 {
		t.Errorf("clampOrtThreads(-5) = %d, want 1", got)
	}
	if got := clampOrtThreads(0); got != 1 {
		t.Errorf("clampOrtThreads(0) = %d, want 1", got)
	}
	if got := clampOrtThreads(4); got != 4 {
		t.Errorf("clampOrtThreads(4) = %d, want 4", got)
	}
	if got := clampOrtThreads(math.MaxInt); got != maxOrtThreads {
		t.Errorf("clampOrtThreads(MaxInt) = %d, want %d", got, maxOrtThreads)
	}
}
