// Platform side of the detached wake command (#840). What differs per system is in wake_process_*.go.

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const wakeLogMaxBytes = 5 << 20

var callerEnvNames = []string{"VISUM_CLIENT_KEY", "VISUM_SERVED_BY_SOCKET", "VISUM_SERVED_PEER_UID"}

var errWakeLock = errors.New("cannot take the wake lock")

// suffix tells a client key's files from the main ones.
type WakeHost struct{ dir, suffix string }

func NewWakeHost(dir string) *WakeHost { return &WakeHost{dir: dir} }

// Its own marker, lock and log (visum#433): one agent never holds another's wake-ups.
func NewKeyWakeHost(dir string, keyID int64) *WakeHost {
	return &WakeHost{dir: dir, suffix: "-key-" + strconv.FormatInt(keyID, 10)}
}

func (h *WakeHost) LogPath() string { return filepath.Join(h.dir, "wake"+h.suffix+".log") }

func (h *WakeHost) runPath() string { return filepath.Join(h.dir, "wake-run"+h.suffix+".json") }

func (h *WakeHost) Exclusive(fn func() error) error {
	if h.dir != "" && h.dir != "." {
		if err := os.MkdirAll(h.dir, 0o700); err != nil {
			return fmt.Errorf("%w in %s: %w", errWakeLock, h.dir, err)
		}
	}
	lock := NewFileLock(filepath.Join(h.dir, "wake-run"+h.suffix+".lock"), true)
	held, err := lock.Acquire()
	if err != nil {
		return fmt.Errorf("%w in %s: %w", errWakeLock, h.dir, err)
	}
	if !held {
		return fmt.Errorf("%w in %s: held by another process", errWakeLock, h.dir)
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

func (h *WakeHost) WriteRun(raw []byte) (err error) {
	dir := filepath.Dir(h.runPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("wake run folder: %w", err)
	}
	f, err := os.CreateTemp(dir, "wake-run-*.tmp")
	if err != nil {
		return fmt.Errorf("wake run temporary file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err := f.Write(raw); err != nil {
		return fmt.Errorf("write wake run: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close wake run: %w", err)
	}
	if err := os.Chmod(f.Name(), 0o600); err != nil {
		return fmt.Errorf("protect wake run: %w", err)
	}
	if err := os.Rename(f.Name(), h.runPath()); err != nil {
		return fmt.Errorf("replace wake run: %w", err)
	}
	return nil
}

// Same pid and same identity: a reused pid is not the same process.
func (h *WakeHost) Alive(run core.WakeRun) bool {
	identity, alive := processIdentity(run.PID)
	return alive && identity == run.Identity
}

func (h *WakeHost) Through() []string { return wakeScopePrefix() }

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
	pid, scope, err := startDetached(argv, h.env(os.Environ()), log)
	if err != nil {
		_, _ = fmt.Fprintf(log, "--- not started: %v\n", err)
		return core.WakeRun{}, err
	}
	// A process already gone has no identity: the marker then holds no run.
	identity, _ := processIdentity(pid)
	return core.WakeRun{PID: pid, Identity: identity, StartedAt: now, Scope: scope}, nil
}

func KeyWakeEnv(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.ContainsFunc(callerEnvNames, func(n string) bool {
			return n == name || runtime.GOOS == "windows" && strings.EqualFold(n, name)
		})
	})
}

func (h *WakeHost) env(environ []string) []string {
	if h.suffix == "" {
		return nil
	}
	return KeyWakeEnv(environ)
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
