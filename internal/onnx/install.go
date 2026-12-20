// Reproducible, SHA-256 verified installer for native Go ONNX semantic search (issue #486):
// downloads the pinned official Microsoft ONNX Runtime archive (`.tgz` / `.zip`) and extracts its
// shared library into the user's local data directory, downloads the quantized ONNX model and
// `tokenizer.json` with Range resume and SHA-256 verification, writes `manifeste.json`, and runs
// the FR/EN smoke test. Zero Python runtime or virtualenv. HTTP client and smoke embedder factory
// are injectable for pure offline unit tests.
package onnx

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ErrChecksumMismatch refuses a downloaded file whose SHA-256 does not match the pinned digest.
var ErrChecksumMismatch = errors.New("sha256 checksum mismatch")

// InstallResult is the structured outcome of `visum search install`.
type InstallResult struct {
	DryRun           bool
	AlreadyInstalled bool
	Installed        bool
	Plan             []string
	SmokeTest        *core.SearchSmokeTestResult
	DurationS        float64
	Log              []string
	State            InstallStatus
}

// SmokeEmbedderFactory builds an embedder for the post-install smoke test (injectable in tests).
type SmokeEmbedderFactory func(Settings) (core.Embedder, func() error, error)

// Installer coordinates downloads, checksum verification, extraction, and the smoke test.
type Installer struct {
	HTTPClient   *http.Client
	SmokeFactory SmokeEmbedderFactory
	Now          func() time.Time
}

// DefaultInstaller returns the production installer using net/http and the native ONNX embedder.
func DefaultInstaller() *Installer {
	return &Installer{
		HTTPClient: &http.Client{Timeout: 5 * time.Minute},
		SmokeFactory: func(s Settings) (core.Embedder, func() error, error) {
			emb, err := NewEmbedder(s)
			if err != nil {
				return nil, nil, err
			}
			return emb, emb.Close, nil
		},
		Now: time.Now,
	}
}

// Install plans or executes the native ONNX Runtime + model installation.
func (inst *Installer) Install(ctx context.Context, s Settings, dryRun, force bool) (InstallResult, error) {
	goos := s.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := s.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	before := InspectInstallation(s)
	_, rtErr := os.Stat(s.LibraryPath())
	_, modelErr := os.Stat(s.ModelPath())
	_, tokErr := os.Stat(s.TokenizerPath())
	plan, err := core.PlanSearchInstall(core.SearchInstallPlanInput{
		Model:          s.Model,
		GOOS:           goos,
		GOARCH:         goarch,
		RuntimeDir:     s.RuntimeDir,
		ModelDir:       s.ModelDir,
		RuntimePresent: rtErr == nil,
		ModelPresent:   modelErr == nil && tokErr == nil,
		Force:          force,
	})
	if err != nil {
		return InstallResult{}, err
	}
	if dryRun {
		return InstallResult{
			DryRun:           true,
			AlreadyInstalled: before.Installed,
			Plan:             plan.Steps,
			State:            before,
		}, nil
	}
	return inst.executeInstall(ctx, s, plan, force)
}

func (inst *Installer) executeInstall(ctx context.Context, s Settings, plan core.SearchInstallPlan, force bool) (InstallResult, error) {
	nowFn := inst.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	started := nowFn()
	logs := []string{}
	if plan.NeedRuntime {
		t0 := nowFn()
		if err := inst.installRuntime(ctx, s, plan.Runtime, force); err != nil {
			return InstallResult{}, err
		}
		logs = append(logs, fmt.Sprintf("ONNX Runtime %s installed: %.0f s", plan.Runtime.Version, nowFn().Sub(t0).Seconds()))
	}
	if err := os.MkdirAll(s.ModelDir, 0o755); err != nil {
		return InstallResult{}, fmt.Errorf("create model directory: %w", err)
	}
	sums := map[string]string{}
	for _, art := range plan.ModelArtifacts {
		sums[art.LocalName] = art.SHA256
		dest := filepath.Join(s.ModelDir, art.LocalName)
		if force {
			_ = os.Remove(dest)
		}
		t0 := nowFn()
		downloaded, err := inst.downloadVerified(ctx, art.URL, dest, art.SHA256, &logs)
		if err != nil {
			return InstallResult{}, err
		}
		if downloaded {
			logs = append(logs, fmt.Sprintf("%s downloaded: %.0f s", art.LocalName, nowFn().Sub(t0).Seconds()))
		}
	}
	if err := writeManifest(s.ModelDir, manifestFile{
		Model:          plan.Model,
		Repository:     plan.Repository,
		SHA256:         sums,
		RuntimeVersion: plan.Runtime.Version,
		InstalledAt:    nowFn().UTC().Format("2006-01-02T15:04:05Z"),
	}); err != nil {
		return InstallResult{}, err
	}
	smoke, err := inst.runSmokeTest(ctx, s)
	if err != nil {
		return InstallResult{}, err
	}
	duration := math.Round(nowFn().Sub(started).Seconds()*10) / 10
	return InstallResult{
		Installed: smoke.OK,
		SmokeTest: &smoke,
		DurationS: duration,
		Log:       logs,
		State:     InspectInstallation(s),
	}, nil
}

func (inst *Installer) installRuntime(ctx context.Context, s Settings, rel core.ONNXRuntimeRelease, force bool) error {
	if force {
		_ = os.RemoveAll(s.RuntimeDir)
	}
	if err := os.MkdirAll(s.RuntimeDir, 0o755); err != nil {
		return fmt.Errorf("create runtime directory: %w", err)
	}
	archivePath := filepath.Join(s.RuntimeDir, rel.ArchiveName)
	defer func() { _ = os.Remove(archivePath) }()
	var logs []string
	if _, err := inst.downloadVerified(ctx, rel.URL, archivePath, rel.SHA256, &logs); err != nil {
		return err
	}
	destLib := filepath.Join(s.RuntimeDir, rel.LibraryName)
	if strings.HasSuffix(rel.ArchiveName, ".zip") {
		if err := extractLibraryFromZip(archivePath, rel.LibraryName, destLib); err != nil {
			return err
		}
	} else {
		if err := extractLibraryFromTGZ(archivePath, rel.LibraryName, destLib); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(s.RuntimeDir, "version.txt"), []byte(rel.Version+"\n"), 0o644)
}

func (inst *Installer) runSmokeTest(ctx context.Context, s Settings) (core.SearchSmokeTestResult, error) {
	factory := inst.SmokeFactory
	if factory == nil {
		factory = DefaultInstaller().SmokeFactory
	}
	emb, closer, err := factory(s)
	if err != nil {
		return core.SearchSmokeTestResult{}, err
	}
	if closer != nil {
		defer func() { _ = closer() }()
	}
	vectors, err := emb.Embed(ctx, core.SearchSmokeTestSentences, core.EmbedDocument)
	if err != nil {
		return core.SearchSmokeTestResult{}, err
	}
	return core.EvaluateSmokeTest(vectors), nil
}

// downloadVerified fetches url into dest with Range resume and verifies its SHA-256 digest before
// atomically renaming `.part` to dest. Returns true when a download occurred.
func (inst *Installer) downloadVerified(ctx context.Context, url, dest, expectedSHA string, logs *[]string) (bool, error) {
	if existing, err := fileSHA256(dest); err == nil && existing == expectedSHA {
		return false, nil
	}
	client := inst.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	part := dest + ".part"
	var lastErr error
	for attempt := 1; attempt <= 4; attempt++ {
		if err := downloadAttempt(ctx, client, url, part); err != nil {
			lastErr = err
			if logs != nil && attempt < 4 {
				*logs = append(*logs, fmt.Sprintf("download interrupted (%v), retry %d/3", err, attempt))
			}
			continue
		}
		lastErr = nil
		break
	}
	if lastErr != nil {
		return false, fmt.Errorf("download failed: %s (%w)", url, lastErr)
	}
	gotSHA, err := fileSHA256(part)
	if err != nil {
		return false, err
	}
	if gotSHA != expectedSHA {
		_ = os.Remove(part)
		return false, fmt.Errorf("%w: %s", ErrChecksumMismatch, filepath.Base(dest))
	}
	if err := os.Rename(part, dest); err != nil {
		return false, fmt.Errorf("install %s: %w", filepath.Base(dest), err)
	}
	return true, nil
}

func downloadAttempt(ctx context.Context, client *http.Client, url, partPath string) error {
	var existingSize int64
	if info, err := os.Stat(partPath); err == nil {
		existingSize = info.Size()
	}
	status, err := fetchIntoPart(ctx, client, url, partPath, existingSize)
	if existingSize > 0 && status == http.StatusRequestedRangeNotSatisfiable {
		_ = os.Remove(partPath)
		_, err = fetchIntoPart(ctx, client, url, partPath, 0)
	}
	return err
}

func fetchIntoPart(ctx context.Context, client *http.Client, url, partPath string, existingSize int64) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if existingSize > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingSize))
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if existingSize > 0 && resp.StatusCode == http.StatusPartialContent {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return resp.StatusCode, err
	}
	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		return resp.StatusCode, copyErr
	}
	return resp.StatusCode, closeErr
}

// isRuntimeLibraryEntry reports whether a tar/zip entry name matches the target shared library
// (either exact filename or versioned shared object such as `libonnxruntime.so.1.32.0` or
// `libonnxruntime.1.32.0.dylib`).
func isRuntimeLibraryEntry(entryName, libName string) bool {
	base := path.Base(strings.ReplaceAll(entryName, "\\", "/"))
	if base == libName {
		return true
	}
	if strings.HasPrefix(libName, "libonnxruntime.so") && strings.HasPrefix(base, "libonnxruntime.so.") {
		return true
	}
	if libName == "libonnxruntime.dylib" && strings.HasPrefix(base, "libonnxruntime.") && strings.HasSuffix(base, ".dylib") {
		return true
	}
	return false
}

func extractLibraryFromTGZ(archivePath, libName, destLib string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || !isRuntimeLibraryEntry(hdr.Name, libName) {
			continue
		}
		return writeExtractedFile(destLib, tr, 0o755)
	}
	return fmt.Errorf("shared library %s not found in archive", libName)
}

func extractLibraryFromZip(archivePath, libName, destLib string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip archive: %w", err)
	}
	defer func() { _ = zr.Close() }()
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() || !isRuntimeLibraryEntry(entry.Name, libName) {
			continue
		}
		rc, err := entry.Open()
		if err != nil {
			return err
		}
		writeErr := writeExtractedFile(destLib, rc, 0o755)
		_ = rc.Close()
		return writeErr
	}
	return fmt.Errorf("shared library %s not found in archive", libName)
}

func writeExtractedFile(dest string, src io.Reader, mode os.FileMode) error {
	part := dest + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(part)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(part)
		return closeErr
	}
	return os.Rename(part, dest)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeManifest(modelDir string, m manifestFile) error {
	data, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(modelDir, "manifeste.json"), data, 0o644) //nolint:misspell // manifest filename shared with Python
}
