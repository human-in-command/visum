// Native ONNX embedder (#486): no Python, no daemon, no open port. The runner is injectable: tests run offline.
package onnx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type Settings struct {
	RuntimeDir  string
	ModelDir    string
	Model       string
	Threads     int
	Nice        int
	BatchSize   int
	PauseMS     int
	BudgetPassS float64
	TimeoutS    float64
	Active      bool
	GOOS        string
	GOARCH      string
}

func (s Settings) LibraryPath() string {
	goos := s.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	return filepath.Join(s.RuntimeDir, core.RuntimeLibraryName(goos))
}

func (s Settings) ModelPath() string {
	return filepath.Join(s.ModelDir, core.SearchModelFile)
}

func (s Settings) TokenizerPath() string {
	return filepath.Join(s.ModelDir, core.SearchTokenizerFile)
}

// MissingFiles lists what is absent on disk for native ONNX inference (empty when installed).
// A stat of the files only: no library or model is loaded.
func MissingFiles(s Settings) []string {
	missing := []string{}
	if _, err := os.Stat(s.LibraryPath()); err != nil {
		missing = append(missing, "ONNX Runtime ("+s.LibraryPath()+")")
	}
	for _, path := range []string{s.ModelPath(), s.TokenizerPath()} {
		if _, err := os.Stat(path); err != nil {
			missing = append(missing, "model ("+path+")")
		}
	}
	return missing
}

type InstallStatus struct {
	Installed      bool
	Missing        []string
	RuntimeDir     string
	RuntimeLib     string
	RuntimeVersion string
	RuntimeSizeMB  float64
	ModelDir       string
	ModelSizeMB    float64
	SHA256         map[string]string
	Model          string
}

type manifestFile struct {
	Model          string            `json:"modele"` //nolint:misspell // manifest key shared with Python
	Repository     string            `json:"depot"`  //nolint:misspell // manifest key shared with Python
	SHA256         map[string]string `json:"sha256"`
	RuntimeVersion string            `json:"runtime_version,omitempty"`
	InstalledAt    string            `json:"installe_le"` //nolint:misspell // manifest key shared with Python
}

func InspectInstallation(s Settings) InstallStatus {
	missing := MissingFiles(s)
	var manifest manifestFile
	manifestPath := filepath.Join(s.ModelDir, "manifeste.json") //nolint:misspell // manifest filename shared with Python
	if data, err := os.ReadFile(manifestPath); err == nil {
		_ = json.Unmarshal(data, &manifest)
	}
	rtVer := manifest.RuntimeVersion
	if rtVer == "" {
		if data, err := os.ReadFile(filepath.Join(s.RuntimeDir, "version.txt")); err == nil {
			rtVer = strings.TrimSpace(string(data))
		}
	}
	return InstallStatus{
		Installed:      len(missing) == 0,
		Missing:        missing,
		RuntimeDir:     s.RuntimeDir,
		RuntimeLib:     s.LibraryPath(),
		RuntimeVersion: rtVer,
		RuntimeSizeMB:  dirSizeMB(s.RuntimeDir),
		ModelDir:       s.ModelDir,
		ModelSizeMB:    dirSizeMB(s.ModelDir),
		SHA256:         manifest.SHA256,
		Model:          s.Model,
	}
}

func dirSizeMB(root string) float64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // unreadable or missing directories report 0 MB
		}
		if d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return math.Round(float64(total)/1e5) / 10
}

type Runner interface {
	Run(inputIDs, attentionMask, tokenTypeIDs []int64, batchSize, seqLen int) ([]float32, int, error)
	Dimension() int
	Close() error
}

type Embedder struct {
	model     string
	tokenizer *core.Tokenizer
	runner    Runner
	maxTokens int
}

var _ core.Embedder = (*Embedder)(nil)

// Returns core.ErrEmbedderUnavailable when files are missing.
func NewEmbedder(s Settings) (*Embedder, error) {
	if missing := MissingFiles(s); len(missing) > 0 {
		return nil, fmt.Errorf("%w: missing %s", core.ErrEmbedderUnavailable, strings.Join(missing, "; "))
	}
	applyNice(s.Nice)
	tokBytes, err := os.ReadFile(s.TokenizerPath())
	if err != nil {
		return nil, fmt.Errorf("%w: read tokenizer: %w", core.ErrEmbedderFailed, err)
	}
	tok, err := core.ParseTokenizerJSON(tokBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrEmbedderFailed, err)
	}
	session, err := NewSession(s.LibraryPath(), s.ModelPath(), s.Threads)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrEmbedderFailed, err)
	}
	return NewEmbedderWithRunner(s.Model, tok, session), nil
}

func NewEmbedderWithRunner(model string, tok *core.Tokenizer, runner Runner) *Embedder {
	if model == "" {
		model = core.DefaultSearchModel
	}
	return &Embedder{
		model:     model,
		tokenizer: tok,
		runner:    runner,
		maxTokens: core.DefaultMaxTokens,
	}
}

func (e *Embedder) Dimension() int {
	if e.runner == nil {
		return 0
	}
	return e.runner.Dimension()
}

func (e *Embedder) Embed(ctx context.Context, texts []string, kind core.EmbedKind) ([][]float32, error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e.tokenizer == nil || e.runner == nil {
		return nil, fmt.Errorf("%w: embedder not initialized", core.ErrEmbedderFailed)
	}
	prefix, err := core.ModelPrefix(e.model, kind)
	if err != nil {
		return nil, err
	}
	prefixed := make([]string, len(texts))
	for i, text := range texts {
		prefixed[i] = prefix + text
	}
	batch := e.tokenizer.EncodeBatch(prefixed, e.maxTokens)
	if batch.BatchSize == 0 || batch.SeqLen == 0 {
		return nil, fmt.Errorf("%w: empty token batch", core.ErrEmbedderFailed)
	}
	hidden, hiddenDim, err := e.runner.Run(batch.InputIDs, batch.AttentionMask, batch.TokenTypeIDs, batch.BatchSize, batch.SeqLen)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrEmbedderFailed, err)
	}
	vectors, err := core.MaskedMeanPoolAndNormalize(hidden, batch.AttentionMask, batch.BatchSize, batch.SeqLen, hiddenDim)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrEmbedderFailed, err)
	}
	if len(vectors) != len(texts) {
		return nil, fmt.Errorf("%w: %w", core.ErrEmbedderFailed, errors.New("unexpected vector count"))
	}
	return vectors, nil
}

func (e *Embedder) Close() error {
	if e == nil || e.runner == nil {
		return nil
	}
	return e.runner.Close()
}
