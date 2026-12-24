// Pure: no database, clock or I/O. The platform starts and watches the detached process (#840).

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	SettingWakeDetach = "detach"
	WakeHeldPrefix    = "held"
	WakeTestLine      = "wakeup test"
)

func WakeHeld(detail string) bool { return strings.HasPrefix(detail, WakeHeldPrefix+":") }

// Off when absent, so an existing file keeps its current behaviour.
func WakeDetach(raw string, tr *Translator) (bool, error) {
	switch strings.ToLower(pythonStrip(raw)) {
	case "", "0", "no", "false", "off":
		return false, nil
	case "1", "yes", "true", "on":
		return true, nil
	}
	return false, &AppError{Code: codeConfigInvalid, Reason: tr.T("msg.notification.detach_invalid")}
}

type WakeLaunch struct {
	Start bool // false: hold the wake-up, an agent is still at work
	Held  int
}

func DecideWakeLaunch(running bool, held int) WakeLaunch {
	if running {
		return WakeLaunch{}
	}
	return WakeLaunch{Start: true, Held: max(0, held)}
}

func WakeLaunchLine(line string, held int, tr *Translator) string {
	if held <= 0 {
		return line
	}
	return line + " " + tr.T("msg.notification.wake_held_count", IntParam("n", int64(held)))
}

// Identity is the process start time: a reused process number is not taken for the agent.
type WakeRun struct {
	PID       int    `json:"pid"`
	Identity  string `json:"identity"`
	StartedAt string `json:"started_at"`
	Scope     bool   `json:"scope,omitempty"`
}

func EncodeWakeRun(run WakeRun) ([]byte, error) {
	raw, err := json.Marshal(run)
	if err != nil {
		return nil, fmt.Errorf("encode wake run: %w", err)
	}
	return raw, nil
}

// An empty or damaged marker names no run.
func DecodeWakeRun(raw []byte) (WakeRun, bool) {
	var run WakeRun
	if err := json.Unmarshal(raw, &run); err != nil || run.PID <= 0 || run.Identity == "" {
		return WakeRun{}, false
	}
	return run, true
}

// A service's whole control group dies with its main process: a detached child then needs its own scope.
func SystemdScopeNeeded(cgroup string) bool {
	for _, line := range strings.Split(cgroup, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) != 3 || (parts[1] != "" && parts[1] != "name=systemd") {
			continue
		}
		return strings.HasSuffix(parts[2], ".service")
	}
	return false
}

type WakeHost interface {
	Exclusive(fn func() error) error
	// nil when there is none.
	ReadRun() ([]byte, error)
	WriteRun(raw []byte) error
	Alive(run WakeRun) bool
	Start(argv []string) (WakeRun, error)
	// Empty when argv is started as it is.
	Through() []string
	LogPath() string
}

type HoldingNotifier interface {
	WakeAfterHeld(ctx context.Context, line string, held int) (ok, heldNow bool, detail string, err error)
}
