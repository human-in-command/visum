// The update lock of a collection pass, read before anything else runs (visum#177): when "collect"
// stands anywhere in argv, the pass waits for a running update (tools/update_runtime.py) and then
// holds the installation, first its tools directory as a gate, then its root until the process ends.
// The installation is found from the executable or the working directory.
package main

import (
	"os"
	"path/filepath"
)

// isCollect reports whether this command line is a collection pass: the word collect stands in argv,
// even when another command merely contains it.
func isCollect(argv []string) bool {
	for _, arg := range argv {
		if arg == "collect" {
			return true
		}
	}
	return false
}

// discoveredInstallDirs finds the gate directory of the installation (its tools folder) and its
// root, from the executable first, then the working directory and their ancestors.
func discoveredInstallDirs() (string, string, bool) {
	var starts []string
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		starts = append(starts, cwd)
	}
	for _, start := range starts {
		if root, ok := installRoot(start); ok {
			return filepath.Join(root, "tools"), root, true
		}
	}
	return "", "", false
}

// installRoot is start, or its nearest ancestor holding tools/update_runtime.py.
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
