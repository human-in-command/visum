//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockEmptyPathLocksNothing(t *testing.T) {
	l := NewFileLock("", false)
	if held, err := l.Acquire(); err != nil || !held {
		t.Fatal("an empty path always answers held")
	}
	l.Release()
}

func TestLockExclusiveNonBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	a := NewFileLock(path, false)
	if held, err := a.Acquire(); err != nil || !held {
		t.Fatal("the first taker holds it")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the lock file is protected 600: %v %v", info.Mode().Perm(), err)
	}
	b := NewFileLock(path, false)
	if held, err := b.Acquire(); err != nil || held {
		t.Fatal("contention is not held and not an error")
	}
	a.Release()
	c := NewFileLock(path, true)
	if held, err := c.Acquire(); err != nil || !held {
		t.Fatal("the freed lock is taken again")
	}
	c.Release()
}

func TestLockOpenFailureIsNotContention(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := NewFileLock(filepath.Join(parent, "x.lock"), false).Acquire()
	if held || err == nil {
		t.Fatalf("open failure = %v, %v", held, err)
	}
}
