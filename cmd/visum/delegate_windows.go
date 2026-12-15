// Handing one command line to the Python implementation under Windows, where a process cannot replace
// itself: a subprocess `python -m visum` with argv unchanged, the whole environment, PYTHONUTF8=1, and
// its exit code and both streams carried back.

//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
)

// delegateToPython runs `python -m visum` with argv unchanged and the whole environment.
func delegateToPython(argv []string, stdout, stderr io.Writer) int {
	path, err := findPython()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "visum: error: "+err.Error())
		return exitExternal
	}
	cmd := exec.Command(path, append([]string{"-m", "visum"}, argv...)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1")
	return exitFromRun(cmd.Run(), stderr)
}
