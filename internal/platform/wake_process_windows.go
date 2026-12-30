// Out of the parent's job object when the job allows it: the Task Scheduler runs actions inside one.

//go:build windows

package platform

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const (
	createNewProcessGroup   = 0x00000200
	createNoWindow          = 0x08000000
	createBreakawayFromJob  = 0x01000000
	processQueryLimitedInfo = 0x1000
	stillActive             = 259
)

func processIdentity(pid int) (string, bool) {
	handle, err := syscall.OpenProcess(processQueryLimitedInfo, false, uint32(pid)) // #nosec G115 -- a process number
	if err != nil {
		return "", false
	}
	defer func() { _ = syscall.CloseHandle(handle) }()
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil || code != stillActive {
		return "", false
	}
	var created, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return "", false
	}
	return strconv.FormatInt(created.Nanoseconds(), 10), true
}

func wakeScopePrefix() []string { return nil }

// A job that refuses breakaway keeps the command in the parent's job.
func startDetached(argv, env []string, log *os.File) (int, bool, error) {
	var err error
	for _, flags := range []uint32{createNewProcessGroup | createNoWindow | createBreakawayFromJob,
		createNewProcessGroup | createNoWindow} {
		cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- configured by the owner, no shell
		cmd.Stdout, cmd.Stderr = log, log
		cmd.Env = env
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
		if err = cmd.Start(); err == nil {
			pid := cmd.Process.Pid
			go func() { _ = cmd.Wait() }()
			return pid, false, nil
		}
	}
	return 0, false, err
}
