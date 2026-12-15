// Tests of the platform file protection, ported from the Python `tests/test_plateforme.py`: the POSIX
// chmod bits, and the no-op behavior kept under Windows by construction.
package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProtectPosixModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX chmod bits")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	applied, err := Protect(file)
	if err != nil || !applied {
		t.Fatalf("protect a file: %v %v", applied, err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("a file goes 600: %v %v", info.Mode().Perm(), err)
	}
	sub := filepath.Join(dir, "s")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := Protect(sub); err != nil {
		t.Fatalf("protect a directory: %v", err)
	}
	if info, err := os.Stat(sub); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("a directory goes 700: %v %v", info.Mode().Perm(), err)
	}
	if _, err := Protect(filepath.Join(dir, "absent")); err == nil {
		t.Error("an absent path is an error")
	}
}
