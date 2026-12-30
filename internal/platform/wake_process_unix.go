// A new session: the end of the pass, its terminal or its process group (launchd kills by group) does not take the agent along.

//go:build unix

package platform

import (
	"os"
	"os/exec"
	"syscall"
)

// The channel gives the end of the process; it is reaped as long as this process lives.
func startSession(argv, env []string, log *os.File) (int, <-chan error, error) {
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- configured by the owner, no shell
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd.Process.Pid, done, nil
}
