// Pure tests of whose wake-ups a call reads (visum#433). No SQLite database is opened.

package store

import (
	"strings"
	"testing"
)

func TestWakeupViewKeepsAKeyToItsOwn(t *testing.T) {
	key := WakeupView{KeyID: 3}
	for name, got := range map[string]string{"waiting": key.waiting("r"), "readable": key.readable("r")} {
		if got != "r.client_key_id=3" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestWakeupViewOfTheConsoleReadsAllAndWaitsForTheMainPath(t *testing.T) {
	console, other := WakeupView{Console: true}, WakeupView{}
	if got := console.readable("reveil"); got != "1=1" {
		t.Errorf("the console lists every wake-up: %s", got)
	}
	if got := other.readable("reveil"); got != other.waiting("reveil") || !strings.Contains(got, "NOT IN") {
		t.Errorf("a caller without a subscription is on the main path: %s", got)
	}
	if console.waiting("reveil") != other.waiting("reveil") {
		t.Error("what waits for the console is what waits for the main path")
	}
}

// Only the caller a wake-up waits for acknowledges it: the console reading every wake-up still waits for the main path.
func TestWakeupViewTellsWhoAcknowledges(t *testing.T) {
	for _, view := range []WakeupView{{}, {KeyID: 3}, {Console: true}} {
		if got := view.columns(); !strings.Contains(got, "("+view.waiting("reveil")+") AS for_caller") {
			t.Errorf("%+v: %s", view, got)
		}
	}
}
