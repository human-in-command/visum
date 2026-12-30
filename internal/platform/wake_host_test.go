package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestKeyWakeHostEnvironment(t *testing.T) {
	environ := []string{"PATH=/bin", "VISUM_CLIENT_KEY=a", "VISUM_SERVED_BY_SOCKET=1", "VISUM_SERVED_PEER_UID=1000",
		"VISUM_LANG=fr", "VISUM_CLIENT_KEY_FILE=b"}
	original := slices.Clone(environ)
	want := []string{"PATH=/bin", "VISUM_LANG=fr", "VISUM_CLIENT_KEY_FILE=b"}
	if got := NewKeyWakeHost(t.TempDir(), 3).env(environ); !slices.Equal(got, want) {
		t.Errorf("key wake environment %q, want %q", got, want)
	}
	if got := NewWakeHost(t.TempDir()).env(environ); got != nil {
		t.Errorf("the main wake inherits everything, got %q", got)
	}
	if !slices.Equal(environ, original) {
		t.Errorf("the input changed: %q", environ)
	}
}

func TestExclusivePreparesAMissingFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "m365")
	ran := false
	if err := NewWakeHost(dir).Exclusive(func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("exclusive: %v, ran %v", err, ran)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Errorf("folder not created: %v", err)
	}
}

func TestWriteRunReplacesTheMarkerAndLeavesNoTemporaryFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	host := NewWakeHost(dir)
	for _, marker := range []string{"first", "second"} {
		if err := host.WriteRun([]byte(marker)); err != nil {
			t.Fatal(err)
		}
		if raw, err := host.ReadRun(); err != nil || string(raw) != marker {
			t.Fatalf("marker = %q, %v", raw, err)
		}
	}
	if info, err := os.Stat(host.runPath()); err != nil ||
		runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("marker protection: %v", err)
	}
	assertNoTemporaryFile(t, dir)
}

func TestWriteRunRemovesTheTemporaryFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	host := NewWakeHost(dir)
	if err := os.MkdirAll(filepath.Join(host.runPath(), "occupied"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := host.WriteRun([]byte("marker")); err == nil {
		t.Fatal("a directory in place of the marker must fail")
	}
	assertNoTemporaryFile(t, dir)
}

func assertNoTemporaryFile(t *testing.T, dir string) {
	t.Helper()
	if left, err := filepath.Glob(filepath.Join(dir, "*.tmp")); err != nil || len(left) != 0 {
		t.Errorf("temporary files left: %v %v", left, err)
	}
}
