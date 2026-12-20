// File protection of the platform layer (ported from `proteger` of `assistant/plateforme.py`): chmod 700
// (directory) / 600 (file) under POSIX; nothing under Windows, where chmod protects nothing — the
// user-only ACL is set on the directories by `deploy/windows/installer.ps1`, and the alerts of a
// missing ACL are read by the pure core (`core.ParseICACLS`).

// Package platform holds the system adapters of the Go binary: the parts that touch the machine the
// binary runs on (file permissions, the exclusive lock, loading assistant.ini from disk), each behind a
// thin, tested surface. Everything that decides lives in the pure core.
package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SamePath reports whether two paths designate the same filesystem entry (`coffre._meme_chemin`).
func SamePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(infoA, infoB)
	}
	absA, err1 := filepath.Abs(a)
	absB, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	if realA, err := filepath.EvalSymlinks(absA); err == nil {
		absA = realA
	}
	if realB, err := filepath.EvalSymlinks(absB); err == nil {
		absB = realB
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(absA, absB)
	}
	return absA == absB
}

// Protect applies owner-only permissions to a path: chmod 700 for a directory, 600 for a file, under
// POSIX (`proteger`). Under Windows it does nothing and answers false: the user-only ACL is set at
// installation, never by the running binary.
func Protect(path string) (bool, error) {
	if runtime.GOOS == "windows" {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	mode := os.FileMode(0o600)
	if info.IsDir() {
		mode = 0o700
	}
	if err := os.Chmod(path, mode); err != nil {
		return false, err
	}
	return true, nil
}
