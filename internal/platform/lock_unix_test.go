// Tests of the POSIX file lock, ported from the Python `tests/test_plateforme.py`: an empty path locks
// nothing, the lock is exclusive and non-blocking answers false, the freed lock is taken again, and the
// lock file is protected 600.

//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockEmptyPathLocksNothing(t *testing.T) {
	l := NewFileLock("", false)
	if !l.Acquire() {
		t.Fatal("an empty path always answers held")
	}
	l.Release()
}

func TestLockExclusiveNonBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	a := NewFileLock(path, false)
	if !a.Acquire() {
		t.Fatal("the first taker holds it")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the lock file is protected 600: %v %v", info.Mode().Perm(), err)
	}
	b := NewFileLock(path, false)
	if b.Acquire() {
		t.Fatal("a second non-blocking taker must fail")
	}
	a.Release()
	c := NewFileLock(path, true) // freed: the blocking one goes through at once
	if !c.Acquire() {
		t.Fatal("the freed lock is taken again")
	}
	c.Release()
}
