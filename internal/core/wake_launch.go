// Pure rules of the detached wake command (`[notification] detach = 1`, issue #840): whether it is on, whether a
// new agent may be started while the previous one still runs, what the line says of the wake-ups that waited, and
// the port through which the platform layer starts and watches the process. No database, no clock, no I/O.

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// SettingWakeDetach is the key of `[notification]` that starts the wake command without waiting for it.
	SettingWakeDetach = "detach"
	// WakeHeldPrefix opens `reveil.notify_detail` of a wake-up that waits for the running agent to end.
	WakeHeldPrefix = "held"
	// WakeTestLine is the line `wakeup test` hands to the wake command.
	WakeTestLine = "wakeup test"
)

// WakeHeld says whether the `notify_detail` of a wake-up marks it as waiting for the running agent to end.
func WakeHeld(detail string) bool { return strings.HasPrefix(detail, WakeHeldPrefix+":") }

// WakeDetach reads `[notification] detach`: off when absent, so an existing file keeps waiting for its command.
func WakeDetach(raw string, tr *Translator) (bool, error) {
	switch strings.ToLower(pythonStrip(raw)) {
	case "", "0", "no", "false", "off":
		return false, nil
	case "1", "yes", "true", "on":
		return true, nil
	}
	return false, &AppError{Code: codeConfigInvalid, Reason: tr.T("msg.notification.detach_invalid")}
}

// WakeLaunch is the decision taken before starting a detached wake command.
type WakeLaunch struct {
	Start bool // false: hold the wake-up, an agent is still at work
	Held  int  // wake-ups that waited and are announced by this start
}

// DecideWakeLaunch keeps one agent at a time: while a run is alive nothing starts; once it has ended the next
// start announces the wake-ups that were held.
func DecideWakeLaunch(running bool, held int) WakeLaunch {
	if running {
		return WakeLaunch{}
	}
	return WakeLaunch{Start: true, Held: max(0, held)}
}

// WakeLaunchLine adds to a wake line the number of wake-ups that waited for the previous run.
func WakeLaunchLine(line string, held int, tr *Translator) string {
	if held <= 0 {
		return line
	}
	return line + " " + tr.T("msg.notification.wake_held_count", IntParam("n", int64(held)))
}

// WakeRun is the marker of the last detached start. Identity is what the system says of that process at its start
// (its start time), so a process number given again to another program is not taken for the agent.
type WakeRun struct {
	PID       int    `json:"pid"`
	Identity  string `json:"identity"`
	StartedAt string `json:"started_at"`
	Scope     bool   `json:"scope,omitempty"` // started in its own systemd scope
}

// EncodeWakeRun is the content of the marker file.
func EncodeWakeRun(run WakeRun) ([]byte, error) {
	raw, err := json.Marshal(run)
	if err != nil {
		return nil, fmt.Errorf("encode wake run: %w", err)
	}
	return raw, nil
}

// DecodeWakeRun reads the marker; an empty or damaged one names no run.
func DecodeWakeRun(raw []byte) (WakeRun, bool) {
	var run WakeRun
	if err := json.Unmarshal(raw, &run); err != nil || run.PID <= 0 || run.Identity == "" {
		return WakeRun{}, false
	}
	return run, true
}

// SystemdScopeNeeded tells from `/proc/self/cgroup` whether this process runs inside a systemd service: the whole
// control group of a service is killed when its main process ends, so a detached child needs a scope of its own.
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

// WakeHost is the platform side of a detached wake command.
type WakeHost interface {
	// Exclusive runs fn while no other Visum process decides a start.
	Exclusive(fn func() error) error
	// ReadRun is the marker of the last start, nil when there is none.
	ReadRun() ([]byte, error)
	WriteRun(raw []byte) error
	// Alive says whether the recorded process still runs.
	Alive(run WakeRun) bool
	// Start starts argv without waiting for it, its output sent to the log file.
	Start(argv []string) (WakeRun, error)
	// Through is what the start is wrapped in on this system, empty when argv is started as it is.
	Through() []string
	// LogPath is where the output of the command goes.
	LogPath() string
}

// HoldingNotifier is a wake channel that may hold a wake-up instead of delivering it. held is the number of
// wake-ups already waiting; heldNow answers that this one waits too.
type HoldingNotifier interface {
	WakeAfterHeld(ctx context.Context, line string, held int) (ok, heldNow bool, detail string, err error)
}
