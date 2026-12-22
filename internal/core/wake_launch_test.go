package core

import (
	"strings"
	"testing"
)

func TestDecideWakeLaunch(t *testing.T) {
	for _, c := range []struct {
		running bool
		held    int
		want    WakeLaunch
	}{
		{false, 0, WakeLaunch{Start: true}},
		{false, 2, WakeLaunch{Start: true, Held: 2}},
		{true, 0, WakeLaunch{}},
		{true, 2, WakeLaunch{}},
	} {
		if got := DecideWakeLaunch(c.running, c.held); got != c.want {
			t.Errorf("DecideWakeLaunch(%v, %d) = %+v, want %+v", c.running, c.held, got, c.want)
		}
	}
}

func TestWakeDetach(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]bool{"": false, "0": false, "1": true, " Yes ": true, "off": false} {
		if got, err := WakeDetach(raw, tr); err != nil || got != want {
			t.Errorf("WakeDetach(%q) = %v, %v; want %v", raw, got, err, want)
		}
	}
	if _, err := WakeDetach("maybe", tr); err == nil {
		t.Error("WakeDetach accepted an unknown value")
	}
}

func TestWakeLaunchLine(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	if got := WakeLaunchLine("wakeup 3: urgent", 0, tr); got != "wakeup 3: urgent" {
		t.Errorf("line without held wake-ups = %q", got)
	}
	if got := WakeLaunchLine("wakeup 3: urgent", 2, tr); !strings.HasPrefix(got, "wakeup 3: urgent ") ||
		!strings.Contains(got, "+2") {
		t.Errorf("line with held wake-ups = %q", got)
	}
}

func TestWakeRunMarker(t *testing.T) {
	run := WakeRun{PID: 42, Identity: "1234", StartedAt: "2026-01-02T03:04:05Z"}
	raw, err := EncodeWakeRun(run)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := DecodeWakeRun(raw); !ok || got != run {
		t.Errorf("DecodeWakeRun = %+v, %v", got, ok)
	}
	for _, damaged := range []string{"", "{", `{"pid":0,"identity":"1"}`, `{"pid":4}`} {
		if _, ok := DecodeWakeRun([]byte(damaged)); ok {
			t.Errorf("DecodeWakeRun(%q) names a run", damaged)
		}
	}
}

func TestSystemdScopeNeeded(t *testing.T) {
	for cgroup, want := range map[string]bool{
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/assistant-collecte.service\n": true,
		"0::/system.slice/cron.service\n":                                             true,
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-term.scope\n": false,
		"0::/\n": false,
		"3:cpu:/x.service\n1:name=systemd:/user.slice/session-2.scope\n": false,
		"": false,
	} {
		if got := SystemdScopeNeeded(cgroup); got != want {
			t.Errorf("SystemdScopeNeeded(%q) = %v, want %v", cgroup, got, want)
		}
	}
}
