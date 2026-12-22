// Tests of the native setting command end to end on a temporary database: the envelope is the
// Python one, byte shapes included, and the writes land in the reglage table.
package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// settingEnv isolates one setting test in a temporary home, config and database.
func settingEnv(t *testing.T) (dir, dbPath string) {
	t.Helper()
	dir = t.TempDir()
	if realDir, err := filepath.EvalSymlinks(dir); err == nil {
		dir = realDir
	}
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", filepath.Join(dir, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
	t.Setenv("ASSISTANT_CONF", filepath.Join(dir, "absent", "visum.ini"))
	dbPath = filepath.Join(dir, "work", "visum.db")
	t.Setenv("ASSISTANT_DB", dbPath)
	t.Setenv("VISUM_LANG", "en")
	t.Setenv("TZ", "UTC")
	return dir, dbPath
}

func decodeEnvelope(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	return doc
}

func settingsOf(t *testing.T, doc map[string]any) []any {
	t.Helper()
	data, _ := doc["data"].(map[string]any)
	settings, _ := data["settings"].([]any)
	if settings == nil {
		t.Fatalf("no settings in %+v", doc)
	}
	return settings
}

func errorReason(t *testing.T, doc map[string]any) (string, string) {
	t.Helper()
	block, _ := doc["error"].(map[string]any)
	reason, _ := block["reason"].(string)
	code, _ := block["code"].(string)
	return code, reason
}

func TestSettingListOnAFreshDatabase(t *testing.T) {
	_, dbPath := settingEnv(t)
	stdout, stderr, code := call(t, "--json", "setting", "list")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	doc := decodeEnvelope(t, stdout)
	if doc["ok"] != true || doc["command"] != "setting list" {
		t.Fatalf("envelope head: %+v", doc)
	}
	settings := settingsOf(t, doc)
	if len(settings) != 13 {
		t.Fatalf("thirteen settings: %d", len(settings))
	}
	first, _ := settings[0].(map[string]any)
	if first["name"] != "wake_hours" || first["value"] != "8-20" || first["space"] != nil {
		t.Errorf("first line: %+v", first)
	}
	// Opening migrated the fresh file to the latest version.
	db, err := store.OpenDepot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var version int64
	err = db.Tx(context.Background(), func(ops core.StoreOps) error {
		var qerr error
		version, qerr = ops.QueryInt64(context.Background(), "PRAGMA user_version")
		return qerr
	})
	if err != nil {
		t.Fatal(err)
	}
	if version != store.LatestVersion {
		t.Errorf("migrated version %d, want %d", version, store.LatestVersion)
	}
}

func TestSettingSetAndReset(t *testing.T) {
	_, _ = settingEnv(t)
	stdout, _, code := call(t, "--json", "setting", "set", "quiet_minutes", "5")
	if code != 0 {
		t.Fatalf("set: exit %d, stdout %s", code, stdout)
	}
	lines := settingsOf(t, decodeEnvelope(t, stdout))
	if len(lines) != 1 {
		t.Fatalf("set answers one line: %d", len(lines))
	}
	line, _ := lines[0].(map[string]any)
	if line["value"] != "5" || line["origin"] != "set" || line["default"] != "2" {
		t.Errorf("set line: %+v", line)
	}
	stdout, _, code = call(t, "--json", "setting", "reset", "quiet_minutes")
	if code != 0 {
		t.Fatalf("reset: exit %d, stdout %s", code, stdout)
	}
	line, _ = settingsOf(t, decodeEnvelope(t, stdout))[0].(map[string]any)
	if line["value"] != "2" || line["origin"] != "default" {
		t.Errorf("after reset the default holds: %+v", line)
	}
	// Text mode renders the same lines without the envelope.
	stdout, _, code = call(t, "setting", "list")
	if code != 0 || !strings.Contains(stdout, "name: wake_hours") || !strings.Contains(stdout, "settings:") {
		t.Errorf("text list: exit %d\n%s", code, stdout)
	}
}

func TestSettingRefusalsCarryThePythonSentences(t *testing.T) {
	_, _ = settingEnv(t)
	for _, c := range []struct {
		name   string
		argv   []string
		reason string
	}{
		{"invalid value", []string{"--json", "setting", "set", "quiet_minutes", "99"},
			"quiet_minutes: invalid value '99' (expected: 0-30)"},
		{"unknown setting", []string{"--json", "setting", "set", "nope", "5"},
			"unknown setting: nope (settings: wake_hours, wake_days, checkpoint_times, quiet_minutes, group_active_days, reply_late_days, case_late_days, meeting_change_days, auto_cap_hourly, auto_cap_daily, auto_block_attachments, access_mode, marking)"},
		{"space on a setting without spaces", []string{"--json", "setting", "set", "quiet_minutes", "5", "--space", "home"},
			"quiet_minutes is the same for every space: no --space"},
		{"undeclared space", []string{"--json", "setting", "set", "wake_hours", "9-18", "--space", "home"},
			"unknown space: home (spaces declared in assistant.ini: -)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stdout, _, code := call(t, c.argv...)
			if code != 2 {
				t.Fatalf("exit %d, stdout %s", code, stdout)
			}
			doc := decodeEnvelope(t, stdout)
			if _, reason := errorReason(t, doc); reason != c.reason {
				t.Errorf("reason %q, want %q", reason, c.reason)
			}
			if doc["command"] != "setting set" {
				t.Errorf("command %v", doc["command"])
			}
		})
	}
}

func TestSettingParserFailures(t *testing.T) {
	_, _ = settingEnv(t)
	for _, c := range []struct {
		name    string
		argv    []string
		command any
		reason  string
	}{
		{"no verb", []string{"--json", "setting"}, "setting", "the following arguments are required: <verb>"},
		{"bad verb", []string{"--json", "setting", "bogus"}, "setting",
			"argument <verb>: invalid choice: 'bogus' (choose from list, reset, set)"},
		{"missing value", []string{"--json", "setting", "set", "quiet_minutes"}, "setting set",
			"the following arguments are required: value"},
		{"missing name and value", []string{"--json", "setting", "set"}, "setting set",
			"the following arguments are required: name, value"},
		{"space without value", []string{"--json", "setting", "set", "quiet_minutes", "5", "--space"}, "setting set",
			"argument --space: expected one argument"},
		{"extra positional", []string{"--json", "setting", "list", "extra"}, nil,
			"unrecognized arguments: extra"},
		{"bad actor", []string{"--json", "--as", "bogus", "setting", "list"}, nil,
			"argument --as: invalid value 'bogus' (choose from: assistant, owner, code)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stdout, _, code := call(t, c.argv...)
			if code != 2 {
				t.Fatalf("exit %d, stdout %s", code, stdout)
			}
			doc := decodeEnvelope(t, stdout)
			if doc["command"] != c.command {
				t.Errorf("command %v, want %v", doc["command"], c.command)
			}
			if _, reason := errorReason(t, doc); reason != c.reason {
				t.Errorf("reason %q, want %q", reason, c.reason)
			}
		})
	}
}

func TestSettingLeafHelpIsNative(t *testing.T) {
	_, _ = settingEnv(t)
	for _, argv := range [][]string{
		{"setting", "--help"},
		{"setting", "list", "--help"},
		{"setting", "set", "--help"},
		{"setting", "reset", "--help"},
	} {
		stdout, stderr, code := call(t, argv...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: exit %d stderr %q", argv, code, stderr)
		}
		if !strings.Contains(stdout, "usage: visum "+strings.Join(argv[:len(argv)-1], " ")) || !strings.Contains(stdout, "-h, --help") {
			t.Fatalf("%v: unexpected help: %s", argv, stdout)
		}
	}
}

func TestSettingAccessModeResetReadsTheFile(t *testing.T) {
	conf := core.DefaultINI(core.SystemLinux)
	if err := conf.Set("general", core.SettingAccessMode, core.AccessModeProtected); err != nil {
		t.Fatal(err)
	}
	// the file says protected: a reset keeps protected, no relaxation, no approval
	if settingChangeRequiresApproval(conf, core.SettingAccessMode, "", false, "", false) {
		t.Error("resetting access_mode while the file says protected must not require approval")
	}
	if settingChangeRequiresApproval(conf, core.SettingAccessMode, core.AccessModeProtected, true, "", false) {
		t.Error("resetting a set protected back to the file's protected mode must not require approval")
	}
	if settingChangeRequiresApproval(conf, core.SettingAccessMode, core.AccessModeOpen, true, "", false) {
		t.Error("resetting a set open while the file says protected must not require approval")
	}
	// nothing protected anywhere: a reset relaxes nothing
	if settingChangeRequiresApproval(nil, core.SettingAccessMode, core.AccessModeOpen, true, "", false) {
		t.Error("resetting a set open with no protected mode anywhere must not require approval")
	}
	// the set value is the only protected one: a reset drops to the file's open, and relaxes
	if !settingChangeRequiresApproval(nil, core.SettingAccessMode, core.AccessModeProtected, true, "", false) {
		t.Error("resetting a set protected with no protected mode in the file must require approval")
	}
}

func TestSettingChangeRequiresApproval(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setting  string
		oldRaw   string
		oldFound bool
		value    string
		isSet    bool
		want     bool
	}{
		{"enable auto_block_attachments from unset", core.SettingAutoBlockAttachments, "", false, "true", true, false},
		{"enable auto_block_attachments from false", core.SettingAutoBlockAttachments, "false", true, "1", true, false},
		{"keep auto_block_attachments on", core.SettingAutoBlockAttachments, "true", true, "true", true, false},
		{"disable auto_block_attachments while on", core.SettingAutoBlockAttachments, "true", true, "false", true, true},
		{"disable auto_block_attachments via 0 while on", core.SettingAutoBlockAttachments, "true", true, "0", true, true},
		{"reset auto_block_attachments while on", core.SettingAutoBlockAttachments, "true", true, "", false, true},
		{"reset auto_block_attachments while off", core.SettingAutoBlockAttachments, "false", true, "", false, false},
		{"disable auto_block_attachments while already off", core.SettingAutoBlockAttachments, "false", true, "false", true, false},
		{"raise active hourly cap", core.SettingAutoCapHourly, "5", true, "10", true, true},
		{"lower active hourly cap", core.SettingAutoCapHourly, "5", true, "2", true, false},
		{"reset active hourly cap", core.SettingAutoCapHourly, "5", true, "", false, true},
		{"enable access_mode protected from open", core.SettingAccessMode, "open", true, "protected", true, false},
		{"enable access_mode protected from unset", core.SettingAccessMode, "", false, "PROTECTED", true, false},
		{"keep access_mode protected", core.SettingAccessMode, "protected", true, "protected", true, false},
		{"keep access_mode open", core.SettingAccessMode, "open", true, "open", true, false},
		{"relax access_mode to open", core.SettingAccessMode, "protected", true, "open", true, true},
		{"reset access_mode while protected", core.SettingAccessMode, "protected", true, "", false, true},
		{"reset access_mode while open", core.SettingAccessMode, "open", true, "", false, false},
		{"reset access_mode unset, nothing in the file", core.SettingAccessMode, "", false, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := settingChangeRequiresApproval(nil, tc.setting, tc.oldRaw, tc.oldFound, tc.value, tc.isSet); got != tc.want {
				t.Errorf("settingChangeRequiresApproval(%q, %q, %v, %q, %v) = %v, want %v",
					tc.setting, tc.oldRaw, tc.oldFound, tc.value, tc.isSet, got, tc.want)
			}
		})
	}
}

// Turning marking on needs the owner's approval; turning it off or resetting it needs none (visum#843).
func TestSettingMarkingApprovalRule(t *testing.T) {
	cases := []struct {
		old   string
		found bool
		value string
		isSet bool
		want  bool
	}{
		{"", false, "1", true, true},
		{"false", true, "on", true, true},
		{"true", true, "true", true, false},
		{"true", true, "0", true, false},
		{"", false, "0", true, false},
		{"true", true, "", false, false},
	}
	for _, c := range cases {
		if got := settingChangeRequiresApproval(nil, core.SettingMarking, c.old, c.found, c.value, c.isSet); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}
