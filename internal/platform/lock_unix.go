// The exclusive file lock under POSIX (ported from the fcntl half of `Verrou` in
// `assistant/plateforme.py`): flock over the standard library syscall package, no third-party module.
// The lock is exclusive, non-blocking by default (Acquire answers false when another process holds it)
// and blocking otherwise; the lock file is created when missing and protected 600.

//go:build unix

package platform

import (
	"os"
	"syscall"
)

// FileLock is an exclusive lock on a file, created and protected when missing. An empty path locks
// nothing: Acquire answers true (an in-memory base).
type FileLock struct {
	path     string
	blocking bool
	file     *os.File
}

// NewFileLock prepares the lock of path. Blocking true waits until the lock is free; false answers at
// once (nothing is locked before Acquire).
func NewFileLock(path string, blocking bool) *FileLock {
	return &FileLock{path: path, blocking: blocking}
}

// Acquire takes the lock: true when it holds it, false when another process does (non-blocking) or the
// file cannot be opened. The lock file is created when missing and protected 600.
func (l *FileLock) Acquire() bool {
	if l.path == "" {
		return true
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	_, _ = Protect(l.path)
	how := syscall.LOCK_EX
	if !l.blocking {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		return false
	}
	l.file = f
	return true
}

// Release gives the lock back. Nothing happens when it is not held.
func (l *FileLock) Release() {
	if l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}
