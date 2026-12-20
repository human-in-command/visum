// Tests of the native `checkpoint list` and `checkpoint close` commands, and their native help.
package main

import (
	"strings"
	"testing"
)

func TestCheckpointListDefaultScope(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "--json", "checkpoint", "list")
	if code != 0 {
		t.Fatalf("list: exit %d stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "checkpoint list" {
		t.Fatalf("command: %v", doc["command"])
	}
	data := dataOf(t, doc)
	schedules, _ := data["schedules"].([]any)
	if len(schedules) != 1 {
		t.Fatalf("one scope on an empty configuration: %v", data["schedules"])
	}
	scope, _ := schedules[0].(map[string]any)
	if scope["scope"] != "default" || scope["slug"] != nil {
		t.Errorf("default scope: %+v", scope)
	}
	times, _ := scope["times"].([]any)
	if len(times) != 3 || times[0] != "08:00" || times[2] != "17:00" {
		t.Errorf("times: %v", times)
	}
	if scope["days"] != "mon-fri" || scope["weekly_report"] != "fri 17:00" || scope["weekly_review"] != "fri 08:00" {
		t.Errorf("schedule texts: %+v", scope)
	}
	next, _ := scope["next"].([]any)
	if len(next) != 3 {
		t.Errorf("three next checkpoints: %v", next)
	}
}

func TestCheckpointCloseAndHelpNative(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "--json", "checkpoint", "close", "--checkpoint", "08:00")
	if code != 0 {
		t.Fatalf("close: exit %d stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "checkpoint close" {
		t.Fatalf("command: %v", doc["command"])
	}
	data := dataOf(t, doc)
	if data["checkpoint"] != "8h" || data["already_closed"] != false {
		t.Errorf("close data: %+v", data)
	}
	for _, argv := range [][]string{
		{"checkpoint", "list", "--help"},
		{"checkpoint", "close", "--help"},
	} {
		stdout, stderr, code := call(t, argv...)
		if code != 0 {
			t.Fatalf("%v: exit %d stderr %q", argv, code, stderr)
		}
		if len(delegatedArgv) != 0 {
			t.Fatalf("%v must render natively, got %v", argv, delegatedArgv)
		}
		if !strings.Contains(stdout, "usage: visum checkpoint") || !strings.Contains(stdout, "-h, --help") {
			t.Fatalf("%v: unexpected help: %s", argv, stdout)
		}
	}
}
