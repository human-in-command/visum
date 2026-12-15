// Tests of the native `checkpoint list` command: the default scope schedules of an absent
// configuration, and delegation of close and leaf help to Python.
package main

import "testing"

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

func TestCheckpointCloseAndHelpDelegate(t *testing.T) {
	settingEnv(t)
	if _, _, code := call(t, "checkpoint", "close"); code != 42 {
		t.Fatalf("close must delegate to Python, exit %d", code)
	}
	if _, _, code := call(t, "checkpoint", "list", "--help"); code != 42 {
		t.Fatalf("leaf help must delegate to Python, exit %d", code)
	}
}
