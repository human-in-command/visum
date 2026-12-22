// The detached start under POSIX (issue #840): a new session, so the end of the collection pass, its terminal or
// its process group (launchd kills by group) does not take the woken agent with it.

//go:build unix

package platform

import (
	"os"
	"os/exec"
	"syscall"
)

// startSession starts argv as the leader of a new session, with no input and its output in log. The returned
// channel gives the end of the process, which is reaped as long as this one lives.
func startSession(argv []string, log *os.File) (int, <-chan error, error) {
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- configured by the owner, no shell
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd.Process.Pid, done, nil
}
