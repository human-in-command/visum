// The update lock of a collection pass (visum#177), taken before anything else runs: it waits for a
// running update (tools/update_runtime.py), passes the tools directory as a gate, then holds the root.
package main

import (
	"os"
	"path/filepath"
)

// True as soon as the word collect stands in argv, even inside another command.
func isCollect(argv []string) bool {
	for _, arg := range argv {
		if arg == "collect" {
			return true
		}
	}
	return false
}

func discoveredInstallDirs() (string, string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", "", false
	}
	return discoveredInstallDirsFrom(exe)
}

func discoveredInstallDirsFrom(exePath string) (string, string, bool) {
	if exePath == "" {
		return "", "", false
	}
	root, ok := installRoot(filepath.Dir(exePath))
	if !ok {
		return "", "", false
	}
	return filepath.Join(root, "tools"), root, true
}

func installRoot(start string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "tools", "update_runtime.py")); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}
