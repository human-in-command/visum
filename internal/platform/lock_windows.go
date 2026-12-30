// Exclusive lock with LockFileEx on the first byte of the file.
// No cgo: the binary stays static.

//go:build windows

package platform

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

// An empty path locks nothing (an in-memory base): Acquire answers true.
type FileLock struct {
	path     string
	blocking bool
	file     *os.File // kept open: closing it would release the lock
}

// Nothing is locked before Acquire.
func NewFileLock(path string, blocking bool) *FileLock {
	return &FileLock{path: path, blocking: blocking}
}

// Passed by pointer, with zero offsets: the first byte of the file.
var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	lockfileExclusive       = 0x00000002
	lockfileFailImmediately = 0x00000001
	errorLockViolation      = syscall.Errno(33)
)

// Created when missing, with the user-only permissions of a fresh file in a protected directory.
func (l *FileLock) Acquire() (bool, error) {
	if l.path == "" {
		return true, nil
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	handle := syscall.Handle(f.Fd())
	flags := uint32(lockfileExclusive)
	if !l.blocking {
		flags |= lockfileFailImmediately
	}
	var overlapped syscall.Overlapped
	ret, _, callErr := lockFileEx.Call(
		uintptr(handle),
		uintptr(flags),
		0,
		1, 0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if ret == 0 {
		_ = f.Close()
		if errors.Is(callErr, errorLockViolation) {
			return false, nil
		}
		return false, &os.PathError{Op: "LockFileEx", Path: l.path, Err: callErr}
	}
	l.file = f
	return true, nil
}

func (l *FileLock) Release() {
	if l.file == nil {
		return
	}
	// Unlocked, then closed, as the Python __exit__ does: both are asked.
	var overlapped syscall.Overlapped
	dll := syscall.NewLazyDLL("kernel32.dll")
	_, _, _ = dll.NewProc("UnlockFileEx").Call(
		uintptr(l.file.Fd()),
		0,
		1, 0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	_ = l.file.Close()
	l.file = nil
}
