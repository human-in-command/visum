// The exclusive file lock under Windows (ported from the msvcrt half of `Verrou` in
// `assistant/plateforme.py`): LockFileEx/UnlockFileEx on the first byte of the lock file, through the
// standard library syscall package and its lazy kernel32 binding — no third-party module, and no cgo:
// the binary stays static. The lock file is created when missing.

//go:build windows

package platform

import (
	"os"
	"syscall"
	"unsafe"
)

// FileLock is an exclusive lock on a file, created when missing. An empty path locks nothing: Acquire
// answers true (an in-memory base).
type FileLock struct {
	path     string
	blocking bool
	file     *os.File // kept open: closing it would release the lock
}

// NewFileLock prepares the lock of path. Blocking true waits until the lock is free; false answers at
// once (nothing is locked before Acquire).
func NewFileLock(path string, blocking bool) *FileLock {
	return &FileLock{path: path, blocking: blocking}
}

// lockFileEx is the kernel32 binding of LockFileEx. The OVERLAPPED structure must be passed by pointer;
// the offsets stay zero (the first byte of the file).
var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	lockfileExclusive       = 0x00000002 // LOCKFILE_EXCLUSIVE_LOCK
	lockfileFailImmediately = 0x00000001 // LOCKFILE_FAIL_IMMEDIATELY
)

// Acquire takes the lock: true when it holds it, false when another process does (non-blocking) or the
// file cannot be opened. The lock file is created when missing, with the user-only permissions of a
// fresh file in a protected directory.
func (l *FileLock) Acquire() bool {
	if l.path == "" {
		return true
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	handle := syscall.Handle(f.Fd())
	flags := uint32(lockfileExclusive)
	if !l.blocking {
		flags |= lockfileFailImmediately
	}
	var overlapped syscall.Overlapped
	ret, _, _ := lockFileEx.Call(
		uintptr(handle),
		uintptr(flags),
		0,
		1, 0, // the first byte of the file
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if ret == 0 {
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
	// UnlockFileEx releases the same first byte; the file is closed afterwards, which releases the
	// lock too — both are asked, as the Python `__exit__` unlocks then closes.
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
