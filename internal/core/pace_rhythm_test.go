package core

import "testing"

func TestSelectPaceAxis(t *testing.T) {
	axis, val, ok := SelectPaceAxis("", " team-1 ", "", "")
	if !ok || axis != "team" || val != "team-1" {
		t.Fatalf("unexpected team selection: axis=%q val=%q ok=%v", axis, val, ok)
	}
	for _, tc := range []struct {
		name                       string
		conv, team, topic, account string
	}{
		{"none", "", "", "", ""},
		{"two", "1", "t1", "", ""},
		{"all", "1", "t1", "top", "acc"},
	} {
		if _, _, ok := SelectPaceAxis(tc.conv, tc.team, tc.topic, tc.account); ok {
			t.Errorf("%s: expected refusal", tc.name)
		}
	}
}

func TestNormalizePaceReason(t *testing.T) {
	if got, ok := NormalizePaceReason("  busy\t afternoon \n"); !ok || got != "busy afternoon" {
		t.Fatalf("unexpected normalization: got=%q ok=%v", got, ok)
	}
	for _, blank := range []string{"", "   ", "\t\n "} {
		if _, ok := NormalizePaceReason(blank); ok {
			t.Errorf("blank reason %q must be refused", blank)
		}
	}
}

func TestValidatePaceStopChoice(t *testing.T) {
	id := int64(3)
	if !ValidatePaceStopChoice(&id, false) {
		t.Error("id alone must be valid")
	}
	if !ValidatePaceStopChoice(nil, true) {
		t.Error("--all alone must be valid")
	}
	if ValidatePaceStopChoice(nil, false) {
		t.Error("neither id nor --all must be refused")
	}
	if ValidatePaceStopChoice(&id, true) {
		t.Error("both id and --all must be refused")
	}
}

func TestSignalsMentions(t *testing.T) {
	if !SignalsMentions("m365") {
		t.Fatal("m365 must signal mentions")
	}
	for _, sys := range []string{"", "gmail", "imap", "sms_gateway", "whatsapp", "gmessages", "demo"} {
		if SignalsMentions(sys) {
			t.Errorf("%q must not signal mentions", sys)
		}
	}
}

func TestCountBlindGroups(t *testing.T) {
	if got := CountBlindGroups([]string{"m365"}); got != 0 {
		t.Fatalf("expected 0 blind groups for m365, got %d", got)
	}
	if got := CountBlindGroups([]string{"m365", "gmail", "whatsapp"}); got != 2 {
		t.Fatalf("expected 2 blind groups, got %d", got)
	}
	if got := CountBlindGroups(nil); got != 0 {
		t.Fatalf("expected 0 blind groups, got %d", got)
	}
}
