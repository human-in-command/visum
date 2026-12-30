// Exclusive file lock with flock (POSIX).

//go:build unix

package platform

import (
	"errors"
	"os"
	"syscall"
)

// An empty path locks nothing (an in-memory base): Acquire answers true.
type FileLock struct {
	path     string
	blocking bool
	file     *os.File
}

// Nothing is locked before Acquire.
func NewFileLock(path string, blocking bool) *FileLock {
	return &FileLock{path: path, blocking: blocking}
}

// The lock file is created when missing and protected 600.
func (l *FileLock) Acquire() (bool, error) {
	if l.path == "" {
		return true, nil
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	_, _ = Protect(l.path)
	how := syscall.LOCK_EX
	if !l.blocking {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return false, nil
		}
		return false, &os.PathError{Op: "flock", Path: l.path, Err: err}
	}
	l.file = f
	return true, nil
}

func (l *FileLock) Release() {
	if l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}
