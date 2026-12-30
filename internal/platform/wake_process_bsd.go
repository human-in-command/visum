// No /proc here: liveness and identity come from ps (#840).

//go:build unix && !linux

package platform

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// A zombie has ended.
func processIdentity(pid int) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", "-o", "stat=,lstart=", "-p", strconv.Itoa(pid)) // #nosec G204 -- a number
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC"}
	out, err := cmd.Output()
	fields := strings.Fields(string(out))
	if err != nil || len(fields) < 2 || strings.HasPrefix(fields[0], "Z") {
		return "", false
	}
	return strings.Join(fields[1:], " "), true
}

// wakeScopePrefix is empty: no service manager kills what a pass leaves behind in another session.
func wakeScopePrefix() []string { return nil }

func startDetached(argv, env []string, log *os.File) (int, bool, error) {
	pid, _, err := startSession(argv, env, log)
	return pid, false, err
}
