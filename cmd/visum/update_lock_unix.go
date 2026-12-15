// The shared update locks under POSIX (the fcntl half of `visum/update_lock.py`, visum#177): two
// shared flock locks, the package directory as a gate taken just long enough to enter, then the root
// held until the process ends. A lock that cannot be taken never prevents a pass.

//go:build unix

package main

import (
	"os"
	"syscall"
)

// holdUpdateLock waits for a running update when argv is a collection pass, then holds the root.
func holdUpdateLock(argv []string) *os.File {
	if !isCollect(argv) {
		return nil
	}
	pkgDir, rootDir, ok := discoveredPackageDirs()
	if !ok {
		return nil
	}
	return holdUpdateLockAt(pkgDir, rootDir)
}

// holdUpdateLockAt takes the two shared locks of one installation and answers the root descriptor.
func holdUpdateLockAt(pkgDir, rootDir string) *os.File {
	gate, err := os.Open(pkgDir)
	if err != nil {
		return nil
	}
	if err := syscall.Flock(int(gate.Fd()), syscall.LOCK_SH); err != nil {
		_ = gate.Close()
		return nil
	}
	root, err := os.Open(rootDir)
	if err != nil {
		_ = gate.Close()
		return nil
	}
	if err := syscall.Flock(int(root.Fd()), syscall.LOCK_SH); err != nil {
		_ = root.Close()
		_ = gate.Close()
		return nil
	}
	_ = gate.Close()
	// The descriptor must survive the exec that hands a pass to Python: clear FD_CLOEXEC.
	_, _, _ = syscall.Syscall(syscall.SYS_FCNTL, root.Fd(), uintptr(syscall.F_SETFD), 0)
	return root
}

// releaseUpdateLock gives the root lock back at the end of the process.
func releaseUpdateLock(held *os.File) {
	if held != nil {
		_ = held.Close()
	}
}
