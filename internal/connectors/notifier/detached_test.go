package notifier

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type fakeWakeHost struct {
	marker   []byte
	alive    bool
	startErr error
	writeErr error
	started  [][]string
}

func (f *fakeWakeHost) Exclusive(fn func() error) error { return fn() }
func (f *fakeWakeHost) ReadRun() ([]byte, error)        { return f.marker, nil }
func (f *fakeWakeHost) Alive(core.WakeRun) bool         { return f.alive }
func (f *fakeWakeHost) Through() []string               { return nil }
func (f *fakeWakeHost) LogPath() string                 { return "wake.log" }

func (f *fakeWakeHost) WriteRun(raw []byte) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.marker = raw
	return nil
}

func (f *fakeWakeHost) Start(argv []string) (core.WakeRun, error) {
	if f.startErr != nil {
		return core.WakeRun{}, f.startErr
	}
	f.started = append(f.started, argv)
	return core.WakeRun{PID: 7, Identity: "x", StartedAt: "2026-01-02T03:04:05Z"}, nil
}

func TestDetachedWakeKeepsOneRun(t *testing.T) {
	host := &fakeWakeHost{}
	n := &DetachedNotifier{Conf: conf(t, "notification", "commande_reveil", "my-agent -p"), Host: host,
		Tr: translator(t)}
	ok, held, _, err := n.WakeAfterHeld(context.Background(), "wakeup 1: urgent", 0)
	if err != nil || !ok || held {
		t.Fatalf("first start = %v, held %v, %v", ok, held, err)
	}
	host.alive = true
	ok, held, _, err = n.WakeAfterHeld(context.Background(), "wakeup 2: urgent", 0)
	if err != nil || ok || !held || len(host.started) != 1 {
		t.Fatalf("while alive = %v, held %v, %v, starts %d", ok, held, err, len(host.started))
	}
	host.alive = false
	if ok, held, _, err = n.WakeAfterHeld(context.Background(), "wakeup 3: urgent", 1); err != nil || !ok || held {
		t.Fatalf("after the run = %v, held %v, %v", ok, held, err)
	}
	want := core.WakeLaunchLine("wakeup 3: urgent", 1, n.Tr)
	if got := host.started[1]; !reflect.DeepEqual(got, []string{"my-agent", "-p", want}) {
		t.Errorf("argv = %q", got)
	}
}

func TestDetachedWakeThatDoesNotStartIsNotStarted(t *testing.T) {
	host := &fakeWakeHost{startErr: errors.New("no user bus")}
	n := &DetachedNotifier{Conf: conf(t, "notification", "commande_reveil", "my-agent"), Host: host,
		Tr: translator(t)}
	ok, held, detail, err := n.WakeAfterHeld(context.Background(), "wakeup 1: urgent", 0)
	if err != nil || ok || held || detail == "" || host.marker != nil {
		t.Fatalf("failed start = %v, held %v, %q, %v, marker %q", ok, held, detail, err, host.marker)
	}
}

func TestDetachedWakeStaysStartedWhenTheMarkerIsNotWritten(t *testing.T) {
	host := &fakeWakeHost{writeErr: errors.New("disk full")}
	n := &DetachedNotifier{Conf: conf(t, "notification", "commande_reveil", "my-agent"), Host: host,
		Tr: translator(t)}
	ok, held, detail, err := n.WakeAfterHeld(context.Background(), "wakeup 1: urgent", 0)
	if err != nil || !ok || held || len(host.started) != 1 || !strings.Contains(detail, "disk full") {
		t.Fatalf("unwritten marker = %v, held %v, %q, %v", ok, held, detail, err)
	}
}

func TestDetachChoosesTheChannelWithoutTimeout(t *testing.T) {
	waited := false
	run := func(_ context.Context, _ []string, timeout time.Duration) (CommandResult, error) {
		waited = timeout == 30*time.Second
		return CommandResult{}, nil
	}
	for detach, wantWaited := range map[string]bool{"": true, "0": true, "1": false} {
		waited = false
		host := &fakeWakeHost{}
		pairs := []string{"notification", "mode", "command", "notification", "commande_reveil", "my-agent"}
		if detach != "" {
			pairs = append(pairs, "notification", "detach", detach)
		}
		n, err := New(conf(t, pairs...), Options{Translator: translator(t), CommandRun: run, Host: host})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := n.Wake(context.Background(), "wakeup 1: urgent"); err != nil {
			t.Fatal(err)
		}
		if waited != wantWaited || (len(host.started) == 1) == wantWaited {
			t.Errorf("detach %q: waited %v, detached starts %d", detach, waited, len(host.started))
		}
	}
}
