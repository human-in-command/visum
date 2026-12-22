// Pure unit tests for optional automatic-mode attachment blocking (#675): default off, enabled
// automatic send with attachments refused, validated proposal / non-automatic / no attachment
// allowed, boolean parsing, and the approval rule for disabling the setting.

package core

import (
	"strings"
	"testing"
)

func TestParseAutoBlockAttachmentsValue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		raw     string
		present bool
		want    bool
	}{
		{"absent defaults false", "", false, false},
		{"blank reads false", "  ", true, false},
		{"false reads false", "false", true, false},
		{"zero reads false", "0", true, false},
		{"invalid reads false", "maybe", true, false},
		{"true reads true", "true", true, true},
		{"TRUE padded reads true", " TRUE ", true, true},
		{"one reads true", "1", true, true},
		{"yes reads true", "yes", true, true},
		{"on reads true", "on", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseAutoBlockAttachmentsValue(tc.raw, tc.present); got != tc.want {
				t.Errorf("ParseAutoBlockAttachmentsValue(%q, %v) = %v, want %v", tc.raw, tc.present, got, tc.want)
			}
		})
	}
}

func TestBlockAttachmentsChangeRequiresApproval(t *testing.T) {
	for _, tc := range []struct {
		name       string
		oldBlocked bool
		newBlocked bool
		want       bool
	}{
		{"off stays off", false, false, false},
		{"turn on from off", false, true, false},
		{"keep on", true, true, false},
		{"turn off while on", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := BlockAttachmentsChangeRequiresApproval(tc.oldBlocked, tc.newBlocked); got != tc.want {
				t.Errorf("BlockAttachmentsChangeRequiresApproval(%v, %v) = %v, want %v",
					tc.oldBlocked, tc.newBlocked, got, tc.want)
			}
		})
	}
}

func TestEvaluateAutoBlockAttachments(t *testing.T) {
	en := mustTranslator(t, "en")
	fr := mustTranslator(t, "fr")

	// Default off: automatic send with attachment is allowed.
	if got := EvaluateAutoBlockAttachments(false, true, true, en); len(got) != 0 {
		t.Fatalf("default off should allow attachments, got %+v", got)
	}

	// Enabled + non-automatic (validated proposal or proposal mode) + attachment: allowed.
	if got := EvaluateAutoBlockAttachments(true, false, true, en); len(got) != 0 {
		t.Fatalf("non-automatic send with attachment should be allowed, got %+v", got)
	}

	// Enabled + automatic + no attachment: allowed.
	if got := EvaluateAutoBlockAttachments(true, true, false, en); len(got) != 0 {
		t.Fatalf("automatic send without attachment should be allowed, got %+v", got)
	}

	// Enabled + automatic + attachment: refused with auto_attachment_blocked (exit 3) in EN and FR.
	for _, tc := range []struct {
		lang string
		tr   *Translator
	}{
		{"en", en},
		{"fr", fr},
	} {
		got := EvaluateAutoBlockAttachments(true, true, true, tc.tr)
		if len(got) != 1 {
			t.Fatalf("%s: expected 1 refusal, got %+v", tc.lang, got)
		}
		if got[0].Code != CodeAutoAttachmentBlocked {
			t.Errorf("%s: code = %q, want %q", tc.lang, got[0].Code, CodeAutoAttachmentBlocked)
		}
		if ExitCode(got[0].Code) != ExitGuardrail {
			t.Errorf("%s: exit = %d, want %d", tc.lang, ExitCode(got[0].Code), ExitGuardrail)
		}
		if !strings.Contains(got[0].Reason, SettingAutoBlockAttachments) || !strings.Contains(got[0].Reason, "--approval") {
			t.Errorf("%s: reason %q does not name %q and --approval", tc.lang, got[0].Reason, SettingAutoBlockAttachments)
		}
		want := map[string]string{"en": "setting auto_block_attachments", "fr": "reglage auto_block_attachments"}[tc.lang]
		if got[0].Rule != want {
			t.Errorf("%s: rule = %q, want %q", tc.lang, got[0].Rule, want)
		}
	}
}
