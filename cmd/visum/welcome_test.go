// Tests of the native `welcome` command on a fresh temporary database: the short counts,
// the full lists, the owner fallback name, and the absence of any welcomed-version write.
package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestWelcomeShortOnAFreshDatabase(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "--json", "welcome", "--short")
	if code != 0 {
		t.Fatalf("welcome short: exit %d, stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != "welcome" {
		t.Fatalf("envelope head: %+v", doc)
	}
	data := dataOf(t, doc)
	if data["owner"] != "the owner" {
		t.Errorf("owner fallback: %v", data["owner"])
	}
	if data["phase"] != "adoption" {
		t.Errorf("phase: %v", data["phase"])
	}
	if data["rules"] != float64(0) || data["follow_rules"] != float64(0) || data["key_people"] != float64(0) {
		t.Errorf("short counts: rules=%v follow=%v people=%v", data["rules"], data["follow_rules"], data["key_people"])
	}
	if data["styles_to_validate"] != float64(0) {
		t.Errorf("styles: %v", data["styles_to_validate"])
	}
	if _, ok := data["new_since"]; ok {
		t.Errorf("no new-since block on a fresh base: %+v", data["new_since"])
	}
	role, _ := data["role"].([]any)
	if len(role) != 4 {
		t.Errorf("short role keeps four lines: %d lines", len(role))
	}
}

func TestWelcomeFullOnAFreshDatabase(t *testing.T) {
	settingEnv(t)
	stdout, _, code := call(t, "--json", "welcome")
	if code != 0 {
		t.Fatalf("welcome: exit %d stdout %s", code, stdout)
	}
	data := dataOf(t, decodeEnvelope(t, stdout))
	role, _ := data["role"].([]any)
	if len(role) != 11 {
		t.Errorf("full role: %d lines", len(role))
	}
	for _, key := range []string{"active_mandates", "open_wakeups", "rules", "key_people", "follow_rules", "preflight", "learning"} {
		if _, ok := data[key]; !ok {
			t.Errorf("welcome key %s missing", key)
		}
	}
	learning, _ := data["learning"].(map[string]any)
	if learning == nil || learning["due"] != false {
		t.Errorf("learning block: %+v", data["learning"])
	}
	// A second full welcome answers the same data (nothing was recorded by the first).
	second, _, code := call(t, "--json", "welcome")
	if code != 0 {
		t.Fatalf("second welcome: exit %d", code)
	}
	again := dataOf(t, decodeEnvelope(t, second))
	if len(again) != len(data) {
		t.Errorf("second welcome keys differ: %d vs %d", len(again), len(data))
	}
	for key, value := range data {
		if key == "new_since" {
			continue
		}
		againValue, ok := again[key]
		if !ok {
			t.Errorf("second welcome lost key %s", key)
			continue
		}
		if !reflect.DeepEqual(value, againValue) {
			t.Errorf("second welcome %s differs", key)
		}
	}
}

func TestWelcomeTextAndExtras(t *testing.T) {
	settingEnv(t)
	stdout, _, code := call(t, "welcome", "--short")
	if code != 0 {
		t.Fatalf("text welcome: exit %d", code)
	}
	if !strings.Contains(stdout, "owner: the owner") {
		t.Errorf("text welcome head: %q", stdout[:minInt(len(stdout), 200)])
	}
	_, _, code = call(t, "--json", "welcome", "extra")
	if code != exitUsage {
		t.Fatalf("extra argument: exit %d", code)
	}
}
