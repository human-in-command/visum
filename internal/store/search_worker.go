// The optional JSONL embedder worker (ported from `assistant/embeddings.py` and the protocol of
// `assistant/embeddings_travailleur.py`): an ephemeral child process, run directly never through a shell,
// speaking one JSON line per batch on stdin and stdout, started under the configured priority with the
// configured threads, and closed when the work is done. Its first line says whether it is ready, each
// batch answers its normalized vectors, and every failure answers as a named embedder failure carrying no
// payload: the search degrades to the lexical answer instead of failing. The process launcher is
// injectable, so tests answer with a stand-in and launch nothing.

//nolint:misspell // the protocol keys shared with Python are French, byte for byte
package store

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// DefaultWorkerTimeout is the worker delay when none is configured (`timeout_s` of the reference).
const DefaultWorkerTimeout = 120 * time.Second

// WorkerSettings is the command of the worker (the `Reglages` of the reference that the command reads):
// the venv Python, the worker script, the model folder, its threads and its nice value.
type WorkerSettings struct {
	Python   string
	Script   string
	ModelDir string
	Threads  int
	Nice     int
}

// Command is the argv of the worker, without a shell (`commande_travailleur`): nice at the configured
// value, the isolated Python, the script, the model folder and the threads.
func (s WorkerSettings) Command() []string {
	return []string{
		"nice", "-n", strconv.Itoa(s.Nice),
		s.Python, "-I", s.Script,
		"--modele", s.ModelDir, //nolint:misspell // worker flag, shared with Python
		"--threads", strconv.Itoa(s.Threads),
	}
}

// MissingWorkerFiles lists what the installation lacks for the settings, empty when installed
// (`verifier_installation`): the venv Python, then the model and tokenizer files of the model folder.
// It only stats files: no model is loaded.
func MissingWorkerFiles(settings WorkerSettings) []string {
	missing := []string{}
	if _, err := os.Stat(settings.Python); err != nil {
		missing = append(missing, "missing venv Python: "+settings.Python)
	}
	for _, name := range []string{"model_quantized.onnx", "tokenizer.json"} {
		path := settings.ModelDir + string(os.PathSeparator) + name
		if _, err := os.Stat(path); err != nil {
			missing = append(missing, "missing model file: "+path)
		}
	}
	return missing
}

// WorkerEnvironment is the environment of the worker: the base (the process environment when nil) with
// the thread count and the no-bytecode flag set, as the reference builds it.
func WorkerEnvironment(threads int, base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	out := make([]string, 0, len(base)+2)
	for _, entry := range base {
		if strings.HasPrefix(entry, "OMP_NUM_THREADS=") || strings.HasPrefix(entry, "PYTHONDONTWRITEBYTECODE=") {
			continue
		}
		out = append(out, entry)
	}
	out = append(out,
		"OMP_NUM_THREADS="+strconv.Itoa(threads),
		"PYTHONDONTWRITEBYTECODE=1",
	)
	return out
}

// The worker protocol lines, with the French keys the Python worker writes and reads.
type workerReadyLine struct {
	Ready     bool   `json:"pret"`   //nolint:misspell // protocol key, shared with Python
	Dimension *int   `json:"dim"`    //nolint:misspell // protocol key, shared with Python
	Error     string `json:"erreur"` //nolint:misspell // protocol key, shared with Python
}

type workerRequestLine struct {
	Texts []string `json:"textes"` //nolint:misspell // protocol key, shared with Python
}

type workerVectorsLine struct {
	Vectors [][]float64 `json:"vecteurs"` //nolint:misspell // protocol key, shared with Python
	Error   string      `json:"erreur"`   //nolint:misspell // protocol key, shared with Python
}

// truncateWorkerDetail caps a worker detail the way the reference caps its reasons.
func truncateWorkerDetail(detail string) string {
	runes := []rune(detail)
	if len(runes) > 300 {
		return string(runes[:300])
	}
	return detail
}

// parseWorkerReady reads the first line of the worker (`Moteur.__enter__`): ready with its dimension, or
// a named failure.
func parseWorkerReady(line string) (int, error) {
	var answer workerReadyLine
	if err := json.Unmarshal([]byte(line), &answer); err != nil {
		return 0, fmt.Errorf("%w: unreadable worker answer", core.ErrEmbedderFailed)
	}
	if answer.Error != "" {
		return 0, fmt.Errorf("%w: %s", core.ErrEmbedderFailed, truncateWorkerDetail(answer.Error))
	}
	if !answer.Ready {
		return 0, fmt.Errorf("%w: worker refused to start", core.ErrEmbedderFailed)
	}
	if answer.Dimension == nil {
		return 0, nil
	}
	return *answer.Dimension, nil
}

// parseWorkerVectors reads one batch answer of the reference: the normalized vectors, exactly
// expected of them and all of one dimension, or a named failure.
func parseWorkerVectors(line string, expected int) ([][]float32, error) {
	var answer workerVectorsLine
	if err := json.Unmarshal([]byte(line), &answer); err != nil {
		return nil, fmt.Errorf("%w: unreadable worker answer", core.ErrEmbedderFailed)
	}
	if answer.Error != "" {
		return nil, fmt.Errorf("%w: %s", core.ErrEmbedderFailed, truncateWorkerDetail(answer.Error))
	}
	if answer.Vectors == nil || len(answer.Vectors) != expected {
		return nil, fmt.Errorf("%w: unexpected vector count", core.ErrEmbedderFailed)
	}
	out := make([][]float32, len(answer.Vectors))
	dimension := -1
	for i, vector := range answer.Vectors {
		if len(vector) == 0 || (dimension >= 0 && len(vector) != dimension) {
			return nil, fmt.Errorf("%w: inconsistent vector dimensions", core.ErrEmbedderFailed)
		}
		dimension = len(vector)
		out[i] = core.NormalizeVector64(vector)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: inconsistent vector dimensions", core.ErrEmbedderFailed)
	}
	return out, nil
}

// encodeWorkerRequest is one batch line for the worker (`ligne_lot`).
func encodeWorkerRequest(texts []string) (string, error) {
	data, err := json.Marshal(workerRequestLine{Texts: texts})
	if err != nil {
		return "", fmt.Errorf("%w: encode the worker request", core.ErrEmbedderFailed)
	}
	return string(data) + "\n", nil
}

// WorkerProcess is one running worker: lines written on stdin, lines read on stdout, then closed.
type WorkerProcess interface {
	WriteLine(line string) error
	ReadLine() (string, error)
	Close() error
}

// WorkerLauncher starts a worker process for an argv and an environment. The real launcher runs the
// command directly; tests inject a stand-in so no process is launched.
type WorkerLauncher func(ctx context.Context, argv []string, env []string) (WorkerProcess, error)

// JSONLWorker is the embedder of a running worker process, for one model. It implements
// core.Embedder: each batch is prefixed with the task prefix of its model and answered by the worker.
// The caller owns it and closes it with Close when the work is done.
type JSONLWorker struct {
	proc    WorkerProcess
	model   string
	timeout time.Duration
	dim     int
	closed  bool
}

var _ core.Embedder = (*JSONLWorker)(nil)

// NewJSONLWorker handshakes with a started worker process: its first line must say it is ready. On any
// failure the process is closed and no worker stands.
func NewJSONLWorker(ctx context.Context, proc WorkerProcess, model string, timeout time.Duration) (*JSONLWorker, error) {
	if timeout <= 0 {
		timeout = DefaultWorkerTimeout
	}
	worker := &JSONLWorker{proc: proc, model: model, timeout: timeout}
	line, err := worker.readLineBounded(ctx)
	if err != nil {
		_ = worker.Close()
		return nil, err
	}
	dim, err := parseWorkerReady(line)
	if err != nil {
		_ = worker.Close()
		return nil, err
	}
	worker.dim = dim
	return worker, nil
}

// LaunchWorkerEmbedder starts the worker command (nil launcher keeps the real one) and handshakes with
// it. A missing command or a refused start is a named embedder failure.
func LaunchWorkerEmbedder(ctx context.Context, argv []string, env []string, model string,
	timeout time.Duration, launch WorkerLauncher) (*JSONLWorker, error) {
	if launch == nil {
		launch = realWorkerLauncher
	}
	proc, err := launch(ctx, argv, env)
	if err != nil {
		return nil, err
	}
	return NewJSONLWorker(ctx, proc, model, timeout)
}

// Dimension is the vector dimension the worker announced at its start, 0 when it announced none.
func (w *JSONLWorker) Dimension() int { return w.dim }

// Embed implements core.Embedder: an empty batch answers empty without any call, as the reference does.
func (w *JSONLWorker) Embed(ctx context.Context, texts []string, kind core.EmbedKind) ([][]float32, error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	prefix, err := core.ModelPrefix(w.model, kind)
	if err != nil {
		return nil, err
	}
	prefixed := make([]string, len(texts))
	for i, text := range texts {
		prefixed[i] = prefix + text
	}
	line, err := encodeWorkerRequest(prefixed)
	if err != nil {
		return nil, err
	}
	if err := w.proc.WriteLine(line); err != nil {
		return nil, fmt.Errorf("%w: write to the worker failed", core.ErrEmbedderFailed)
	}
	answer, err := w.readLineBounded(ctx)
	if err != nil {
		return nil, err
	}
	return parseWorkerVectors(answer, len(texts))
}

// Close closes the worker stdin and waits for it to end, killing it past the bound.
func (w *JSONLWorker) Close() (err error) {
	if w.closed {
		return nil
	}
	w.closed = true
	if cerr := w.proc.Close(); cerr != nil {
		return fmt.Errorf("%w: close the worker", core.ErrEmbedderFailed)
	}
	return nil
}

// workerReadResult is one finished line read of the worker.
type workerReadResult struct {
	line string
	err  error
}

// readLineBounded reads one line within the timeout and the call context. A line that does not arrive in
// time fails named; the blocked read ends when the caller closes the worker. The read runs in its own
// goroutine and the wait polls it at a coarse step: a batch takes seconds, so a few milliseconds of
// polling latency change nothing.
func (w *JSONLWorker) readLineBounded(ctx context.Context) (string, error) {
	var mu sync.Mutex
	var result *workerReadResult
	go func() {
		line, err := w.proc.ReadLine()
		mu.Lock()
		result = &workerReadResult{line: line, err: err}
		mu.Unlock()
	}()
	deadline := time.Now().Add(w.timeout)
	for {
		mu.Lock()
		got := result
		mu.Unlock()
		if got != nil {
			if got.err != nil {
				if errors.Is(got.err, io.EOF) {
					return "", fmt.Errorf("%w: worker exited", core.ErrEmbedderFailed)
				}
				return "", fmt.Errorf("%w: read from the worker failed", core.ErrEmbedderFailed)
			}
			return got.line, nil
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !time.Now().Before(deadline) {
			return "", fmt.Errorf("%w: worker timed out", core.ErrEmbedderFailed)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// realWorkerProcess is the real child process: stdin and stdout pipes, stderr discarded, ended by
// closing stdin with a kill past the bound.
type realWorkerProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	reader   *bufio.Reader
	mu       sync.Mutex
	finished bool
	closed   bool
}

var _ WorkerProcess = (*realWorkerProcess)(nil)

// realWorkerLauncher runs the command directly, never through a shell.
func realWorkerLauncher(ctx context.Context, argv []string, env []string) (WorkerProcess, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("%w: empty worker command", core.ErrEmbedderUnavailable)
	}
	if env == nil {
		env = os.Environ()
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: (%T)", core.ErrEmbedderFailed, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: (%T)", core.ErrEmbedderFailed, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: (%T)", core.ErrEmbedderFailed, err)
	}
	worker := &realWorkerProcess{
		cmd: cmd, stdin: stdin, reader: bufio.NewReader(stdout),
	}
	go func() {
		_ = cmd.Wait()
		worker.mu.Lock()
		worker.finished = true
		worker.mu.Unlock()
	}()
	return worker, nil
}

// WriteLine writes one protocol line and flushes it to the pipe.
func (p *realWorkerProcess) WriteLine(line string) error {
	_, err := io.WriteString(p.stdin, line)
	if err != nil {
		return fmt.Errorf("write to the worker: %w", err)
	}
	return nil
}

// ReadLine reads one protocol line from the worker stdout.
func (p *realWorkerProcess) ReadLine() (string, error) {
	line, err := p.reader.ReadString('\n')
	if err != nil && line != "" {
		return strings.TrimRight(line, "\r\n"), nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// isFinished reports whether the worker process has ended.
func (p *realWorkerProcess) isFinished() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.finished
}

// waitForWorkerFinish polls a finished flag until it stands or the timeout passes, and answers whether
// it stood in time.
func waitForWorkerFinish(isFinished func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for !isFinished() {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
	return true
}

// Close closes stdin, waits a bounded time for the worker to end, then kills it.
func (p *realWorkerProcess) Close() (err error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.mu.Unlock()
	_ = p.stdin.Close()
	if waitForWorkerFinish(p.isFinished, 10*time.Second) {
		return nil
	}
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	_ = waitForWorkerFinish(p.isFinished, 10*time.Second)
	return nil
}
