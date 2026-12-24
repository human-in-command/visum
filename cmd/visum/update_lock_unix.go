// Two shared flocks (visum#177): the tools directory as a gate held just long enough to enter, then the root
// until the process ends. A lock that cannot be taken never prevents a pass.

//go:build unix

package main

import (
	"os"
	"syscall"
)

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

func releaseUpdateLock(held *os.File) {
	if held != nil {
		_ = held.Close()
	}
}
