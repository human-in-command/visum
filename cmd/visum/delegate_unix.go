// Handing one command line to the Python implementation under POSIX: the process replaces itself with
// `python3 -m visum` (the update-lock descriptor survives the replacement), so the exit code and both
// streams are Python's own. With redirected streams a subprocess carries the same line instead.

//go:build unix

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// delegateToPython runs `python -m visum` with argv unchanged and the whole environment.
func delegateToPython(argv []string, stdout, stderr io.Writer) int {
	path, err := findPython()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "visum: error: "+err.Error())
		return exitExternal
	}
	if stdout == os.Stdout && stderr == os.Stderr {
		line := append([]string{path, "-m", "visum"}, argv...)
		if err := syscall.Exec(path, line, os.Environ()); err != nil {
			_, _ = fmt.Fprintf(stderr, "visum: error: cannot start the Python implementation: %v\n", err)
			return exitExternal
		}
		return exitOK // never reached when Exec succeeds
	}
	cmd := exec.Command(path, append([]string{"-m", "visum"}, argv...)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = os.Environ()
	return exitFromRun(cmd.Run(), stderr)
}
