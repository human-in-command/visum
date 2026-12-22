// The platform side of the detached wake command (issue #840): the marker and log files in the state folder, the
// lock that lets one process at a time decide a start, and the start itself. What a system does differently
// (own session, liveness, systemd scope) is in the wake_process_*.go files.

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// wakeLogMaxBytes is the size past which the wake log is set aside (one previous file is kept).
const wakeLogMaxBytes = 5 << 20

var errWakeLock = errors.New("cannot take the wake lock")

// WakeHost implements core.WakeHost in one state folder. suffix tells the files of a client key from the main ones.
type WakeHost struct{ dir, suffix string }

// NewWakeHost keeps the marker, the lock and the log of the wake command in dir.
func NewWakeHost(dir string) *WakeHost { return &WakeHost{dir: dir} }

// NewKeyWakeHost is NewWakeHost for the wake command of one client key (visum#433): its own marker, lock and log, so
// that one agent at work holds only its own wake-ups.
func NewKeyWakeHost(dir string, keyID int64) *WakeHost {
	return &WakeHost{dir: dir, suffix: "-key-" + strconv.FormatInt(keyID, 10)}
}

// LogPath is where the output of the command goes.
func (h *WakeHost) LogPath() string { return filepath.Join(h.dir, "wake"+h.suffix+".log") }

func (h *WakeHost) runPath() string { return filepath.Join(h.dir, "wake-run"+h.suffix+".json") }

// Exclusive runs fn under the wake lock.
func (h *WakeHost) Exclusive(fn func() error) error {
	lock := NewFileLock(filepath.Join(h.dir, "wake-run"+h.suffix+".lock"), true)
	if !lock.Acquire() {
		return fmt.Errorf("%w in %s", errWakeLock, h.dir)
	}
	defer lock.Release()
	return fn()
}

// ReadRun is the marker of the last start, nil when there is none.
func (h *WakeHost) ReadRun() ([]byte, error) {
	raw, err := os.ReadFile(h.runPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

// WriteRun replaces the marker.
func (h *WakeHost) WriteRun(raw []byte) error {
	return os.WriteFile(h.runPath(), raw, 0o600)
}

// Alive says whether the recorded process still runs: same number and same identity.
func (h *WakeHost) Alive(run core.WakeRun) bool {
	identity, alive := processIdentity(run.PID)
	return alive && identity == run.Identity
}

// Through is what the start is wrapped in on this system.
func (h *WakeHost) Through() []string { return wakeScopePrefix() }

// Start starts argv in a session of its own, its output appended to the log, and does not wait for it.
func (h *WakeHost) Start(argv []string) (core.WakeRun, error) {
	// Looked up first: behind a wrapper, a missing program would only show in the log.
	if _, err := exec.LookPath(argv[0]); err != nil {
		return core.WakeRun{}, err
	}
	log, err := h.openLog()
	if err != nil {
		return core.WakeRun{}, err
	}
	defer func() { _ = log.Close() }()
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = fmt.Fprintf(log, "--- %s %q\n", now, argv)
	pid, scope, err := startDetached(argv, log)
	if err != nil {
		_, _ = fmt.Fprintf(log, "--- not started: %v\n", err)
		return core.WakeRun{}, err
	}
	// A process already gone has no identity left: the marker then holds no run, which is the truth.
	identity, _ := processIdentity(pid)
	return core.WakeRun{PID: pid, Identity: identity, StartedAt: now, Scope: scope}, nil
}

func (h *WakeHost) openLog() (*os.File, error) {
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return nil, fmt.Errorf("wake log folder: %w", err)
	}
	if info, err := os.Stat(h.LogPath()); err == nil && info.Size() > wakeLogMaxBytes {
		_ = os.Rename(h.LogPath(), h.LogPath()+".1")
	}
	f, err := os.OpenFile(h.LogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("wake log: %w", err)
	}
	_, _ = Protect(h.LogPath())
	return f, nil
}
