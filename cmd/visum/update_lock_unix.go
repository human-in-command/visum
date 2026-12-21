// The shared update locks under POSIX (visum#177): two shared flock locks, the tools directory as a
// gate taken just long enough to enter, then the root held until the process ends. A lock that cannot
// be taken never prevents a pass.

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
	gateDir, rootDir, ok := discoveredInstallDirs()
	if !ok {
		return nil
	}
	return holdUpdateLockAt(gateDir, rootDir)
}

// holdUpdateLockAt takes the two shared locks of one installation and answers the root descriptor.
func holdUpdateLockAt(gateDir, rootDir string) *os.File {
	gate, err := os.Open(gateDir)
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
	return root
}

// releaseUpdateLock gives the root lock back at the end of the process.
func releaseUpdateLock(held *os.File) {
	if held != nil {
		_ = held.Close()
	}
}
