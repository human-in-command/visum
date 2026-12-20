// Tests of the native `state` command on a fresh temporary database: the translated envelope,
// the seeded settings, the vault rights without a token, and native leaf help and extras.
package main

import (
	"strings"
	"testing"
)

func dataOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	data, _ := doc["data"].(map[string]any)
	if data == nil {
		t.Fatalf("no data in %+v", doc)
	}
	return data
}

func TestStateOnAFreshDatabase(t *testing.T) {
	_, dbPath := settingEnv(t)
	stdout, stderr, code := call(t, "--json", "state")
	if code != 0 {
		t.Fatalf("state: exit %d, stdout %s stderr %q", code, stdout, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["ok"] != true || doc["command"] != "state" {
		t.Fatalf("envelope head: %+v", doc)
	}
	data := dataOf(t, doc)
	if data["installed_version"] != "0.22.0rc1" {
		t.Errorf("installed version: %v", data["installed_version"])
	}
	if data["last_welcomed_version"] != nil {
		t.Errorf("no welcomed version yet: %v", data["last_welcomed_version"])
	}
	if data["collect_mode"] != "real" {
		t.Errorf("seeded collect mode: %v", data["collect_mode"])
	}
	if data["phase"] != "adoption" {
		t.Errorf("seeded phase: %v", data["phase"])
	}
	audit, _ := data["write_audit"].(map[string]any)
	if audit == nil || audit["consistent"] != true || audit["db_sends"] != float64(0) {
		t.Errorf("write audit: %+v", audit)
	}
	dbBlock, _ := data["db"].(map[string]any)
	if dbBlock == nil || dbBlock["path"] != dbPath {
		t.Errorf("db block: %+v", dbBlock)
	}
	rights, _ := data["rights"].(map[string]any)
	if rights == nil || rights["valid"] != false {
		t.Fatalf("rights without a token: %+v", rights)
	}
	if reason, _ := rights["error"].(string); !strings.Contains(reason, "not connected") {
		t.Errorf("rights reason: %q", reason)
	}
	chats, _ := data["chats_notes"].([]any)
	if len(chats) != 1 {
		t.Fatalf("one notes chat by default: %v", data["chats_notes"])
	}
	chat, _ := chats[0].(map[string]any)
	if chat["ref"] != "48:notes" || chat["channel"] != nil || chat["messages"] != float64(0) {
		t.Errorf("empty notes chat: %+v", chat)
	}
}

func TestStateLeafHelpAndExtras(t *testing.T) {
	settingEnv(t)
	stdout, stderr, code := call(t, "state", "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("state help: exit %d stderr %q", code, stderr)
	}
	if len(delegatedArgv) != 0 {
		t.Fatalf("state help must render natively, got %v", delegatedArgv)
	}
	if !strings.Contains(stdout, "usage: visum state") || !strings.Contains(stdout, "application status") {
		t.Fatalf("state help: %s", stdout)
	}
	stdout, _, code = call(t, "--json", "state", "extra")
	if code != 2 {
		t.Fatalf("extra argument: exit %d stdout %s", code, stdout)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["command"] != nil {
		t.Fatalf("unrecognized arguments carry no command: %+v", doc)
	}
}
