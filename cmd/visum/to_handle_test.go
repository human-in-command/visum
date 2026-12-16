// Tests of the native `to-handle` command on a fresh temporary database: the grouped and
// per-message views empty, the explained state of a missing message, the parser refusals of
// `--why` and `--checkpoint`, and the delegation of the first checkpoint to Python.
package main

import (
	"strings"
	"testing"
)

func TestToHandleOnAFreshDatabase(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "--json", "to-handle")
	if code != 0 {
		t.Fatalf("to-handle: exit %d, stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["ok"] != true || doc["command"] != "to-handle" {
		t.Fatalf("envelope head: %+v", doc)
	}
	data := dataOf(t, doc)
	if data["total"] != float64(0) {
		t.Errorf("total: %v", data["total"])
	}
	for _, section := range []string{"to_handle", "first_contacts", "to_confirm", "to_read", "cases"} {
		items, _ := data[section].([]any)
		if items == nil {
			t.Errorf("%s section missing: %+v", section, data[section])
			continue
		}
		if len(items) != 0 {
			t.Errorf("%s section not empty: %v", section, items)
		}
	}
	states, _ := data["states"].(map[string]any)
	if states == nil || states["to_handle"] != float64(0) || states["closed"] != float64(0) {
		t.Errorf("states: %+v", data["states"])
	}
}

func TestToHandleMessagesAndWhyViews(t *testing.T) {
	settingEnv(t)
	stdout, _, code := call(t, "--json", "to-handle", "--messages", "--all")
	if code != 0 {
		t.Fatalf("messages view: exit %d stdout %s", code, stdout)
	}
	data := dataOf(t, decodeEnvelope(t, stdout))
	for _, key := range []string{"messages", "to_confirm", "to_read", "informational", "handled"} {
		if _, ok := data[key].([]any); !ok {
			t.Errorf("messages view key %s: %+v", key, data[key])
		}
	}
	stdout, _, code = call(t, "--json", "to-handle", "--why", "999")
	if code != 0 {
		t.Fatalf("why view: exit %d stdout %s", code, stdout)
	}
	data = dataOf(t, decodeEnvelope(t, stdout))
	why, _ := data["why"].([]any)
	if len(why) != 1 {
		t.Fatalf("why entries: %+v", data["why"])
	}
	entry, _ := why[0].(map[string]any)
	if entry["id"] != float64(999) || entry["state"] != nil || entry["cause"] != "not_found" {
		t.Errorf("missing why entry: %+v", entry)
	}
}

func TestToHandleTextScreen(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "to-handle")
	if code != 0 {
		t.Fatalf("text screen: exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "0 conversation(s) to handle") {
		t.Errorf("screen summary: %q", stdout)
	}
}

func TestToHandleParserRefusals(t *testing.T) {
	settingEnv(t)
	_, _, code := call(t, "--json", "to-handle", "--why")
	if code != exitUsage {
		t.Fatalf("why without value: exit %d", code)
	}
	stdout, _, code := call(t, "--json", "to-handle", "--checkpoint", "3h")
	if code != exitUsage {
		t.Fatalf("unknown checkpoint: exit %d stdout %s", code, stdout)
	}
	_, reason := errorReason(t, decodeEnvelope(t, stdout))
	if !strings.Contains(reason, "unknown checkpoint") || !strings.Contains(reason, "08:00") {
		t.Errorf("unknown checkpoint reason: %q", reason)
	}
	stdout, _, code = call(t, "--json", "to-handle", "--limit", "abc")
	if code != exitUsage {
		t.Fatalf("invalid limit: exit %d stdout %s", code, stdout)
	}
}

func TestToHandleFirstCheckpointDelegates(t *testing.T) {
	settingEnv(t)
	stdout, _, code := call(t, "--json", "to-handle", "--checkpoint", "8h")
	if code != 42 || stdout != "delegated\n" {
		t.Fatalf("the first checkpoint stays with Python: exit %d stdout %q", code, stdout)
	}
	stdout, _, code = call(t, "--json", "to-handle", "--checkpoint", "13h")
	if code != 0 {
		t.Fatalf("later checkpoint is native: exit %d stdout %s", code, stdout)
	}
}
