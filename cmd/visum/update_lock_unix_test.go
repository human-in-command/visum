// Tests of the POSIX update locks on a temporary installation layout.

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestHoldUpdateLockAtLocksTheRoot(t *testing.T) {
	root := t.TempDir()
	gateDir := filepath.Join(root, "tools")
	if err := os.MkdirAll(gateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	held := holdUpdateLockAt(gateDir, root)
	if held == nil {
		t.Fatal("the locks were not taken")
	}
	defer releaseUpdateLock(held)
	if held.Name() != root {
		t.Errorf("the held descriptor is %s, want the root %s", held.Name(), root)
	}
	// An exclusive non-blocking lock on the root must now fail, and a shared one succeed.
	probe, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Close() }()
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Error("an exclusive lock took a root held shared")
		_ = syscall.Flock(int(probe.Fd()), syscall.LOCK_UN)
	}
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Errorf("a shared lock on a shared-held root: %v", err)
	}
}

func TestHoldUpdateLockAtMissingFoldersRefusesNothing(t *testing.T) {
	if held := holdUpdateLockAt(filepath.Join(t.TempDir(), "absent"), t.TempDir()); held != nil {
		releaseUpdateLock(held)
		t.Error("a lock that cannot be taken prevents nothing")
	}
}
