package platform

import (
	"os"
	"path/filepath"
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
