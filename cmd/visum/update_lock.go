// The update lock of a collection pass, read before anything else runs (ported from
// `visum/update_lock.py`): when "collect" stands anywhere in argv, the pass waits for a running update
// and then holds the installation, first the package directory as a gate, then its root until the
// process ends. The directories are found from PYTHONPATH, the executable, or the working directory.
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

// discoveredPackageDirs finds the Python package directory (the folder holding update_lock.py) and its
// root, from PYTHONPATH first, then the executable and the working directory and their ancestors.
func discoveredPackageDirs() (string, string, bool) {
	for _, entry := range filepath.SplitList(os.Getenv("PYTHONPATH")) {
		if entry == "" {
			continue
		}
		if root, ok := packageRoot(entry); ok {
			return filepath.Join(root, "visum"), root, true
		}
	}
	if exe, err := os.Executable(); err == nil {
		if root, ok := packageRoot(filepath.Dir(exe)); ok {
			return filepath.Join(root, "visum"), root, true
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if root, ok := packageRoot(cwd); ok {
			return filepath.Join(root, "visum"), root, true
		}
	}
	return "", "", false
}

// packageRoot is start, or its nearest ancestor holding visum/update_lock.py.
func packageRoot(start string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "visum", "update_lock.py")); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}
