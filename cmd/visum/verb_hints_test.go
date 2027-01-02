package main

import (
	"bytes"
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
		{argv: []string{"message", "read", "46"}, fix: "to read a message: `visum message show <id>`"},
		{argv: []string{"message", "get", "46"}, fix: "to read a message: `visum message show <id>`"},
		{argv: []string{"message", "open", "46"}, fix: "to read a message: `visum message show <id>`"},
		{argv: []string{"message", "view", "46"}, fix: "to read a message: `visum message show <id>`"},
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

func TestUnknownVerbHintIsSentInJSONToo(t *testing.T) {
	stdout, stderr, code := call(t, "--json", "checkpoint", "status")
	if code != exitUsage || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "to-handle --checkpoint") {
		t.Fatalf("json error has no hint: %q", stdout)
	}
}

func TestUnknownVerbHintIsTranslated(t *testing.T) {
	t.Setenv("VISUM_LANG", "fr")
	var out, errs bytes.Buffer
	if code := run([]string{"checkpoint", "status"}, &out, &errs); code != exitUsage {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errs.String(), "pour lire un point") {
		t.Fatalf("stderr = %q", errs.String())
	}
}

func TestUnknownMessageReadHintsAreTranslated(t *testing.T) {
	t.Setenv("VISUM_LANG", "fr")
	for _, verb := range []string{"read", "get", "open", "view"} {
		var out, errs bytes.Buffer
		if code := run([]string{"message", verb, "46"}, &out, &errs); code != exitUsage || out.Len() != 0 {
			t.Fatalf("%s: exit %d, stdout %q", verb, code, out.String())
		}
		if !strings.Contains(errs.String(), "pour lire un message : `visum message show <id>`") {
			t.Fatalf("%s: stderr = %q", verb, errs.String())
		}
	}
}

func TestUnknownMessageReadHintInJSON(t *testing.T) {
	stdout, stderr, code := call(t, "--json", "message", "read", "46")
	if code != exitUsage || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "visum message show") {
		t.Fatalf("JSON error has no hint: %q", stdout)
	}
}
