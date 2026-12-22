// What Linux does for the detached wake command (issue #840): liveness from /proc, and a systemd scope of its own
// when Visum runs as a service, whose whole control group is killed when the pass ends.

//go:build linux

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// scopeTimeout bounds the talk with the user's systemd.
const scopeTimeout = 10 * time.Second

var errScope = errors.New("systemd-run cannot put the wake command in its own scope")

// processIdentity is the start time of a running process (field 22 of /proc/<pid>/stat); a zombie has ended.
func processIdentity(pid int) (string, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", false
	}
	// The program name, in parentheses, may hold spaces: the fields are read after its closing parenthesis.
	fields := strings.Fields(string(raw[strings.LastIndexByte(string(raw), ')')+1:]))
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" {
		return "", false
	}
	return fields[19], true
}

// wakeScopePrefix is the systemd-run call the command goes through when this process is in a service.
func wakeScopePrefix() []string {
	cgroup, err := os.ReadFile("/proc/self/cgroup")
	if err != nil || !core.SystemdScopeNeeded(string(cgroup)) {
		return nil
	}
	return []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "--"}
}

// startDetached starts argv in a new session, through a scope when needed.
func startDetached(argv []string, log *os.File) (int, bool, error) {
	prefix := wakeScopePrefix()
	if prefix == nil {
		pid, _, err := startSession(argv, log)
		return pid, false, err
	}
	prefix, err := probeScope(prefix)
	if err != nil {
		return 0, false, err
	}
	pid, done, err := startSession(append(prefix, argv...), log)
	if err != nil {
		return 0, false, err
	}
	return pid, true, awaitScope(pid, done)
}

// probeScope checks that a scope can be opened before the real start. Recent versions expand `$VAR` in the
// arguments of a scope unless told not to; older ones do not know the option.
func probeScope(prefix []string) ([]string, error) {
	last := len(prefix) - 1
	literal := append(append([]string{}, prefix[:last]...), "--expand-environment=no", "--")
	var out []byte
	var err error
	for _, candidate := range [][]string{literal, prefix} {
		ctx, cancel := context.WithTimeout(context.Background(), scopeTimeout)
		args := append(append([]string{}, candidate[1:]...), "true")
		out, err = exec.CommandContext(ctx, candidate[0], args...).CombinedOutput() // #nosec G204 -- constants
		cancel()
		if err == nil {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("%w: %w %s", errScope, err, strings.TrimSpace(string(out)))
}

// awaitScope waits until the command has left this service's control group: before that, the end of the pass would
// still kill it. A command that already ended successfully has done its work.
func awaitScope(pid int, done <-chan error) error {
	own, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return fmt.Errorf("%w: %w", errScope, err)
	}
	deadline := time.After(scopeTimeout)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		child, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
		if err == nil && len(child) > 0 && string(child) != string(own) {
			return nil
		}
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("%w: %w", errScope, err)
			}
			return nil
		case <-deadline:
			// Reported as not started, so it must not go on: the end of the pass would cut it at any point.
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
			return fmt.Errorf("%w: still in the service after %s", errScope, scopeTimeout)
		case <-tick.C:
		}
	}
}
