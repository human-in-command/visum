package main

import (
	"strings"
	"testing"
)

func TestUnknownVerbHintsNameTheCommandThatWorks(t *testing.T) {
	for _, c := range []struct {
		argv []string
		fix  string
	}{
		{argv: []string{"checkpoint", "status"}, fix: "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`"},
		{argv: []string{"checkpoint", "show"}, fix: "to read a checkpoint: `visum to-handle --checkpoint`; then `visum checkpoint close`"},
		{argv: []string{"message", "list"}, fix: "to find a message: `visum message search`"},
		{argv: []string{"delivery", "list"}, fix: "to see the sends with an unknown outcome: `visum delivery uncertain`"},
		{argv: []string{"register", "list"}, fix: "to read the decision log: `visum register show`"},
	} {
		stdout, stderr, code := call(t, c.argv...)
		if code != exitUsage || stdout != "" {
			t.Fatalf("%v: exit %d, stdout %q", c.argv, code, stdout)
		}
		if !strings.Contains(stderr, "invalid choice: '"+c.argv[1]+"'") {
			t.Fatalf("%v: the verb is not refused any more: %q", c.argv, stderr)
		}
		if !strings.Contains(stderr, "  fix: "+c.fix+"\n") {
			t.Fatalf("%v: fix line = %q, want %q", c.argv, stderr, c.fix)
		}
	}
}

func TestUnknownVerbWithoutAHintAnswersAsBefore(t *testing.T) {
	_, stderr, code := call(t, "brief", "bogus")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "fix: `visum --help`, `visum <object> <verb> --help`") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCheckpointHelpSaysHowToReadOne(t *testing.T) {
	stdout, _, code := call(t, "checkpoint", "--help")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	// The help wraps its lines, so the sentence is checked with its spaces collapsed.
	flat := strings.Join(strings.Fields(stdout), " ")
	if !strings.Contains(flat, "to read a checkpoint before closing it: `visum to-handle --checkpoint`") {
		t.Fatalf("help does not say how to read a checkpoint: %q", stdout)
	}
}

func TestUnknownVerbHintIsSentInJSONToo(t *testing.T) {
	stdout, stderr, code := call(t, "--json", "checkpoint", "status")
	if code != exitUsage || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "to-handle --checkpoint") {
		t.Fatalf("json error has no hint: %q", stdout)
	}
}
