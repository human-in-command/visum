package main

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// TestWakeupTestExitPerStatus: one run per status gives its exit code. A command that did not start, timed out or
// ended with a non-zero status is an external failure (exit 4) whose reason is the run's detail; a command that
// started, a run held by the previous one, and an exit of 0 are no failure.
func TestWakeupTestExitPerStatus(t *testing.T) {
	cases := []struct {
		name string
		ran  wakeupTestRun
		want int // the exit code; 0 when the run is no failure
	}{
		{"started", wakeupTestRun{status: "started", detail: "wake started"}, 0},
		{"held", wakeupTestRun{status: "held", detail: "wake held"}, 0},
		{"exited 0", wakeupTestRun{status: "exited", exited: true, code: 0, detail: "ok"}, 0},
		{"exited non-zero", wakeupTestRun{status: "exited", exited: true, code: 3, detail: "code 3 : boom"}, 4},
		{"timeout", wakeupTestRun{status: "timeout", detail: "wake command stopped after 30 s"}, 4},
		{"not started", wakeupTestRun{status: "not_started", detail: "wake command not started: no such file"}, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := wakeupTestFailure(tc.ran)
			if tc.want == 0 {
				if err != nil {
					t.Fatalf("failure = %v, want none", err)
				}
				return
			}
			var failure core.Failure
			if !errors.As(err, &failure) {
				t.Fatalf("failure = %v (%T), want a core.Failure", err, err)
			}
			if got := failure.Exit(); got != tc.want {
				t.Errorf("exit = %d, want %d", got, tc.want)
			}
			if failure.Error() != tc.ran.detail {
				t.Errorf("reason = %q, want the run's detail %q", failure.Error(), tc.ran.detail)
			}
		})
	}
}
