// Unit tests of the JSONL worker client (ported from the engine cases of tests/test_lot_n15.py): the
// handshake, the task prefixes sent, the batch answers and their refusals, the command line, and the
// close. A stand-in process answers: no real process is launched, no model is loaded.

//nolint:misspell // the protocol keys shared with Python are French, byte for byte
package store

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// fakeWorkerProcess is a stand-in worker: queued answer lines, recorded written lines, a close flag.
type fakeWorkerProcess struct {
	lines   []string
	written []string
	closed  bool
}

func (f *fakeWorkerProcess) WriteLine(line string) error {
	f.written = append(f.written, line)
	return nil
}

func (f *fakeWorkerProcess) ReadLine() (string, error) {
	if len(f.lines) == 0 {
		return "", io.EOF
	}
	line := f.lines[0]
	f.lines = f.lines[1:]
	return line, nil
}

func (f *fakeWorkerProcess) Close() error {
	f.closed = true
	return nil
}

// writtenTexts reads the texts of the i-th written request line.
func writtenTexts(t *testing.T, proc *fakeWorkerProcess, i int) []string {
	t.Helper()
	var request workerRequestLine
	if err := json.Unmarshal([]byte(proc.written[i]), &request); err != nil {
		t.Fatalf("written line %d: %v", i, err)
	}
	return request.Texts
}

func TestWorkerHandshakePrefixesAndClose(t *testing.T) {
	proc := &fakeWorkerProcess{lines: []string{
		`{"pret": true, "dim": 2}`,
		`{"vecteurs": [[1, 0]]}`,
		`{"vecteurs": [[0, 1]]}`,
	}}
	worker, err := NewJSONLWorker(context.Background(), proc, "multilingual-e5-small", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if worker.Dimension() != 2 {
		t.Errorf("dimension: got %d", worker.Dimension())
	}
	if _, err := worker.Embed(context.Background(), []string{"texte un"}, core.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	if got := writtenTexts(t, proc, 0); len(got) != 1 || got[0] != "passage: texte un" {
		t.Fatalf("document batch: got %q", got)
	}
	if _, err := worker.Embed(context.Background(), []string{"famille"}, core.EmbedQuery); err != nil {
		t.Fatal(err)
	}
	if got := writtenTexts(t, proc, 1); len(got) != 1 || got[0] != "query: famille" {
		t.Fatalf("query batch: got %q", got)
	}
	if proc.closed {
		t.Error("worker closed before Close")
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if !proc.closed {
		t.Error("worker not closed by Close")
	}
	if err := worker.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
}

func TestWorkerEmptyBatchCallsNothing(t *testing.T) {
	proc := &fakeWorkerProcess{lines: []string{`{"pret": true, "dim": 2}`}}
	worker, err := NewJSONLWorker(context.Background(), proc, core.DefaultSearchModel, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := worker.Embed(context.Background(), nil, core.EmbedDocument)
	if err != nil || len(vectors) != 0 {
		t.Fatalf("empty batch: %v %v", vectors, err)
	}
	if len(proc.written) != 0 {
		t.Fatalf("empty batch wrote: %q", proc.written)
	}
}

func TestWorkerRefusedStartCloses(t *testing.T) {
	proc := &fakeWorkerProcess{lines: []string{`{"erreur": "ImportError: onnxruntime"}`}}
	_, err := NewJSONLWorker(context.Background(), proc, core.DefaultSearchModel, time.Second)
	if !errors.Is(err, core.ErrEmbedderFailed) {
		t.Fatalf("refused start: err %v", err)
	}
	if !proc.closed {
		t.Error("refused worker not closed")
	}
}

func TestWorkerBatchFailure(t *testing.T) {
	proc := &fakeWorkerProcess{lines: []string{
		`{"pret": true, "dim": 2}`,
		`{"erreur": "boom"}`,
	}}
	worker, err := NewJSONLWorker(context.Background(), proc, core.DefaultSearchModel, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Embed(context.Background(), []string{"texte"}, core.EmbedDocument); !errors.Is(err, core.ErrEmbedderFailed) {
		t.Fatalf("batch failure: err %v", err)
	}
}

func TestParseWorkerVectorsInvalidAnswers(t *testing.T) {
	for _, line := range []string{
		"pas du json", //nolint:misspell // invalid answer case, shared with Python
		"[]",
		`{"erreur": "boom"}`,
		`{"vecteurs": []}`,
		`{"vecteurs": [[1], [1, 2]]}`,
		`{"vecteurs": [["a"]]}`,
		`{"vecteurs": [[1]]}`,
	} {
		if _, err := parseWorkerVectors(line, 2); !errors.Is(err, core.ErrEmbedderFailed) {
			t.Errorf("answer %q: err %v", line, err)
		}
	}
	vectors, err := parseWorkerVectors(`{"vecteurs": [[3, 4], [0, 2]]}`, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 2 || vectors[0][0] < 0.59 || vectors[0][0] > 0.61 {
		t.Fatalf("normalized batch: got %v", vectors)
	}
	if dim, err := parseWorkerReady(`{"pret": true, "dim": 384}`); err != nil || dim != 384 {
		t.Fatalf("ready: dim %d err %v", dim, err)
	}
	if _, err := parseWorkerReady(`{"pret": false}`); !errors.Is(err, core.ErrEmbedderFailed) {
		t.Errorf("not ready: err %v", err)
	}
}

func TestWorkerCommandAndEnvironment(t *testing.T) {
	settings := WorkerSettings{
		Python: filepath.Join("venv", "bin", "python"), Script: "worker.py",
		ModelDir: filepath.Join("modeles", "modele"), Threads: 2, Nice: 15,
	}
	argv := settings.Command()
	want := []string{"nice", "-n", "15", settings.Python, "-I", settings.Script,
		"--modele", settings.ModelDir, "--threads", "2"} //nolint:misspell // worker flag, shared with Python
	if len(argv) != len(want) {
		t.Fatalf("command: got %q", argv)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Errorf("command[%d]: got %q want %q", i, argv[i], want[i])
		}
	}
	env := WorkerEnvironment(3, []string{"OMP_NUM_THREADS=9", "PATH=/bin"})
	foundThreads, foundNoBytecode := false, false
	for _, entry := range env {
		if entry == "OMP_NUM_THREADS=3" {
			foundThreads = true
		}
		if entry == "PYTHONDONTWRITEBYTECODE=1" {
			foundNoBytecode = true
		}
		if entry == "OMP_NUM_THREADS=9" {
			t.Error("old thread count kept")
		}
	}
	if !foundThreads || !foundNoBytecode {
		t.Errorf("environment: got %q", env)
	}
}

func TestLaunchWorkerEmbedderWithFakeLauncher(t *testing.T) {
	proc := &fakeWorkerProcess{lines: []string{
		`{"pret": true, "dim": 2}`,
		`{"vecteurs": [[1, 0]]}`,
	}}
	var gotArgv, gotEnv []string
	launcher := func(_ context.Context, argv []string, env []string) (WorkerProcess, error) {
		gotArgv = append([]string(nil), argv...)
		gotEnv = append([]string(nil), env...)
		return proc, nil
	}
	worker, err := LaunchWorkerEmbedder(context.Background(),
		[]string{"nice", "-n", "15", "python", "-I", "worker.py"},
		WorkerEnvironment(2, nil), core.DefaultSearchModel, time.Second, launcher)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotArgv) == 0 || gotArgv[0] != "nice" {
		t.Fatalf("launcher argv: %q", gotArgv)
	}
	hasThreads := false
	for _, entry := range gotEnv {
		if entry == "OMP_NUM_THREADS=2" {
			hasThreads = true
		}
	}
	if !hasThreads {
		t.Errorf("launcher env misses the threads: %q", gotEnv)
	}
	if _, err := worker.Embed(context.Background(), []string{"texte"}, core.EmbedDocument); err != nil {
		t.Fatal(err)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMissingWorkerFiles(t *testing.T) {
	dir := t.TempDir()
	settings := WorkerSettings{
		Python:   filepath.Join(dir, "venv", "bin", "python"),
		Script:   "worker.py",
		ModelDir: filepath.Join(dir, "modeles", "modele"),
		Threads:  2, Nice: 15,
	}
	if got := MissingWorkerFiles(settings); len(got) != 3 {
		t.Fatalf("missing everything: got %q", got)
	}
	for _, path := range []string{
		settings.Python,
		filepath.Join(settings.ModelDir, "model_quantized.onnx"),
		filepath.Join(settings.ModelDir, "tokenizer.json"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := MissingWorkerFiles(settings); len(got) != 0 {
		t.Fatalf("installed: got %q", got)
	}
	if !strings.Contains(settings.Command()[3], "python") {
		t.Errorf("command python: %q", settings.Command())
	}
}
