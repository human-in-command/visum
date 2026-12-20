// Pure tests of the `watch` pieces that need no database: the options, the clock arithmetic and the stop.
package main

import (
	"context"
	"testing"
	"time"
)

func TestFloatArgAcceptsNumbersOnly(t *testing.T) {
	for _, ok := range []string{"300", "0.5", " 7 ", "1e3"} {
		if _, err := floatArg(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	if _, err := floatArg("soon"); err == nil || err.Error() != "invalid float value: 'soon'" {
		t.Errorf("a word must be refused as the reference parser does, got %v", err)
	}
}

func TestSecondsNeverOverflows(t *testing.T) {
	if got := seconds(1.5); got != 1500*time.Millisecond {
		t.Errorf("1.5 s = %v", got)
	}
	if got := seconds(1e30); got <= 0 {
		t.Errorf("a huge interval must stay positive, got %v", got)
	}
}

func TestSleepUntilStopWakesAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	sleepUntilStop(ctx, time.Hour)
	if time.Since(start) > time.Second {
		t.Errorf("a stopped watch must not sleep")
	}
}

func TestSleepUntilStopEndsWithItsDelay(t *testing.T) {
	start := time.Now()
	sleepUntilStop(context.Background(), 30*time.Millisecond)
	if elapsed := time.Since(start); elapsed < 25*time.Millisecond || elapsed > time.Second {
		t.Errorf("slept %v", elapsed)
	}
}

func TestWatchDeclTakesTheCollectOptionsButTeams(t *testing.T) {
	flags := map[string]bool{}
	for _, opt := range watchDecl().decl.options {
		flags[opt.flag] = true
	}
	for _, want := range []string{"--interval", "--with-teams", "--teams-interval", "--turns", "--shadow", "--dry-run",
		"--force", "--no-conversation", "--space", "--category", "--account", "--tool", "--connector"} {
		if !flags[want] {
			t.Errorf("%s is missing", want)
		}
	}
	if flags["--teams"] {
		t.Errorf("--teams belongs to collect, not to watch")
	}
}
