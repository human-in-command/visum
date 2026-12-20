// Pure offline unit tests of the native ONNX installer: dry-run planning, force planning, archive
// library extraction (.tgz and .zip), SHA-256 verification and mismatch cleanup, with zero network
// calls and zero real model load.
package onnx

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

type stubRoundTripper struct {
	payloads     map[string][]byte
	calls        int
	rangeHeaders []string
}

func (s *stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	s.calls++
	rng := req.Header.Get("Range")
	s.rangeHeaders = append(s.rangeHeaders, rng)
	body, ok := s.payloads[req.URL.String()]
	if !ok {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(bytes.NewReader(nil)),
			Header:     make(http.Header),
		}, nil
	}
	if strings.HasPrefix(rng, "bytes=") && strings.HasSuffix(rng, "-") {
		offset, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"))
		if err == nil && offset >= len(body) {
			return &http.Response{
				StatusCode: http.StatusRequestedRangeNotSatisfiable,
				Body:       io.NopCloser(bytes.NewReader(nil)),
				Header:     make(http.Header),
			}, nil
		}
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func TestInstallerDryRunTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	rt := &stubRoundTripper{}
	inst := &Installer{HTTPClient: &http.Client{Transport: rt}}
	s := Settings{
		RuntimeDir: filepath.Join(dir, "onnxruntime"),
		ModelDir:   filepath.Join(dir, "modeles", core.DefaultSearchModel),
		Model:      core.DefaultSearchModel,
		GOOS:       "linux",
		GOARCH:     "amd64",
	}
	res, err := inst.Install(context.Background(), s, true, false)
	if err != nil {
		t.Fatalf("dry-run install: %v", err)
	}
	if !res.DryRun || res.AlreadyInstalled || len(res.Plan) != 3 {
		t.Fatalf("dry-run result: %+v", res)
	}
	if rt.calls != 0 {
		t.Errorf("dry-run made %d HTTP calls, want 0", rt.calls)
	}
	if _, err := os.Stat(s.RuntimeDir); !os.IsNotExist(err) {
		t.Errorf("dry-run created runtime dir")
	}
}

func TestDownloadVerifiedChecksumPassAndReject(t *testing.T) {
	dir := t.TempDir()
	good := []byte("verified-onnx-fixture-bytes")
	sum := sha256.Sum256(good)
	goodHex := hex.EncodeToString(sum[:])

	rt := &stubRoundTripper{
		payloads: map[string][]byte{
			"https://example.test/good.bin": good,
			"https://example.test/bad.bin":  []byte("tampered"),
		},
	}
	inst := &Installer{HTTPClient: &http.Client{Transport: rt}}
	destGood := filepath.Join(dir, "good.bin")
	downloaded, err := inst.downloadVerified(context.Background(), "https://example.test/good.bin", destGood, goodHex, nil)
	if err != nil || !downloaded {
		t.Fatalf("good download: downloaded=%v err=%v", downloaded, err)
	}
	// Second call is idempotent and makes no new HTTP request.
	before := rt.calls
	downloaded, err = inst.downloadVerified(context.Background(), "https://example.test/good.bin", destGood, goodHex, nil)
	if err != nil || downloaded || rt.calls != before {
		t.Fatalf("idempotent download: downloaded=%v err=%v calls=%d->%d", downloaded, err, before, rt.calls)
	}
	// Bad checksum removes .part and refuses.
	destBad := filepath.Join(dir, "bad.bin")
	if _, err := inst.downloadVerified(context.Background(), "https://example.test/bad.bin", destBad, goodHex, nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("bad checksum: err=%v want ErrChecksumMismatch", err)
	}
	if _, err := os.Stat(destBad + ".part"); !os.IsNotExist(err) {
		t.Errorf("bad checksum left .part behind")
	}
}

func TestDownloadVerifiedResetsStalePartOn416(t *testing.T) {
	dir := t.TempDir()
	good := []byte("verified-onnx-fixture-bytes")
	sum := sha256.Sum256(good)
	goodHex := hex.EncodeToString(sum[:])

	rt := &stubRoundTripper{
		payloads: map[string][]byte{
			"https://example.test/resume.bin": good,
		},
	}
	inst := &Installer{HTTPClient: &http.Client{Transport: rt}}
	dest := filepath.Join(dir, "resume.bin")
	// Leave a complete-length stale .part from an interrupted run so the first request gets 416.
	stale := bytes.Repeat([]byte("X"), len(good))
	if err := os.WriteFile(dest+".part", stale, 0o644); err != nil {
		t.Fatal(err)
	}

	downloaded, err := inst.downloadVerified(context.Background(), "https://example.test/resume.bin", dest, goodHex, nil)
	if err != nil || !downloaded {
		t.Fatalf("resume after 416: downloaded=%v err=%v", downloaded, err)
	}
	if rt.calls != 2 || rt.rangeHeaders[0] == "" || rt.rangeHeaders[1] != "" {
		t.Fatalf("expected Range request (416) followed by full GET, got calls=%d ranges=%v", rt.calls, rt.rangeHeaders)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, good) {
		t.Fatalf("installed payload: %q err=%v", got, err)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Errorf("stale .part still present after recovery")
	}
}

func TestExtractLibraryFromTGZAndZip(t *testing.T) {
	dir := t.TempDir()
	// Synthetic .tgz with a versioned Linux shared library.
	tgzPath := filepath.Join(dir, "ort.tgz")
	var tgzBuf bytes.Buffer
	gz := gzip.NewWriter(&tgzBuf)
	tw := tar.NewWriter(gz)
	payload := []byte("ELF-fixture-lib")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "onnxruntime-linux-x64-1.32.0/lib/libonnxruntime.so.1.32.0",
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tgzPath, tgzBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	destSO := filepath.Join(dir, "libonnxruntime.so")
	if err := extractLibraryFromTGZ(tgzPath, "libonnxruntime.so", destSO); err != nil {
		t.Fatalf("extract tgz: %v", err)
	}
	gotSO, err := os.ReadFile(destSO)
	if err != nil || !bytes.Equal(gotSO, payload) {
		t.Fatalf("extracted .so: %q err %v", gotSO, err)
	}

	// Synthetic .zip with Windows DLL.
	zipPath := filepath.Join(dir, "ort.zip")
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, err := zw.Create("onnxruntime-win-x64-1.32.0/lib/onnxruntime.dll")
	if err != nil {
		t.Fatal(err)
	}
	dllPayload := []byte("PE-fixture-dll")
	if _, err := w.Write(dllPayload); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, zipBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	destDLL := filepath.Join(dir, "onnxruntime.dll")
	if err := extractLibraryFromZip(zipPath, "onnxruntime.dll", destDLL); err != nil {
		t.Fatalf("extract zip: %v", err)
	}
	gotDLL, err := os.ReadFile(destDLL)
	if err != nil || !bytes.Equal(gotDLL, dllPayload) {
		t.Fatalf("extracted .dll: %q err %v", gotDLL, err)
	}
}
