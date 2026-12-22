package core

import (
	"strings"
	"testing"
)

func TestHealthWakeupNamesWhereWhatAndFix(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: CollectionHealth{
		TokenInvalid: true, Account: "work", Connector: "m365", ErrorCode: CodeAuthRequired}}
	wakeup, err := healthWakeup(state, tr)
	if err != nil || wakeup == nil {
		t.Fatalf("healthWakeup = %+v, %v", wakeup, err)
	}
	for _, want := range []string{"account work, connector m365", "auth_required", "visum connection --account work"} {
		if !strings.Contains(wakeup.Detail, want) {
			t.Errorf("detail %q misses %q", wakeup.Detail, want)
		}
	}
	if n := strings.Count(wakeup.Detail, "visum connection"); n != 1 {
		t.Errorf("the sign-in fix is told %d times: %q", n, wakeup.Detail)
	}
}

func TestHealthWakeupFailuresAndBridgeFixes(t *testing.T) {
	tr := mustTranslator(t, "en")
	state := WakeupState{Now: wakeAt(0), Zone: parisZone(t), Health: CollectionHealth{
		ConsecutiveFailures: 4, SignalRefused: true, Connector: "imap", ErrorCode: CodeExternal}}
	wakeup, err := healthWakeup(state, tr)
	if err != nil || wakeup == nil {
		t.Fatalf("healthWakeup = %+v, %v", wakeup, err)
	}
	for _, want := range []string{"connector imap: ", "external", "visum connection --state --connector imap", "visum help bridge"} {
		if !strings.Contains(wakeup.Detail, want) {
			t.Errorf("detail %q misses %q", wakeup.Detail, want)
		}
	}
}

func TestHealthWakeupOffHours(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name   string
		health CollectionHealth
		told   bool
	}{
		{"dead by failures", CollectionHealth{ConsecutiveFailures: 3}, true},
		{"dead by token", CollectionHealth{TokenInvalid: true}, true},
		{"two failures", CollectionHealth{ConsecutiveFailures: 2}, false},
		{"bridge only", CollectionHealth{SignalRefused: true}, false},
		{"unreadable chats only", CollectionHealth{UnreadableChats: []string{"a"}}, false},
		{"repeated warning only", CollectionHealth{RepeatedWarnings: []RepeatedWarning{{Passes: 5, Text: "x"}}}, false},
		{"dead, told today", CollectionHealth{TokenInvalid: true, LastAlertAt: "2026-10-16T06:10:00Z"}, false},
	} {
		wakeup, err := healthWakeup(WakeupState{Now: wakeAt(0), Zone: parisZone(t), OutsideHours: true, Health: c.health}, tr)
		if err != nil || (wakeup != nil) != c.told {
			t.Errorf("%s: %+v, %v, want told=%v", c.name, wakeup, err, c.told)
		}
		if wakeup != nil && (strings.Contains(wakeup.Detail, "bridge") || strings.Contains(wakeup.Detail, "unreadable")) {
			t.Errorf("%s: a trouble that waits for the window is told: %q", c.name, wakeup.Detail)
		}
	}
}

func TestPassErrorCode(t *testing.T) {
	for status, want := range map[string]string{
		"ECHEC : ErreurAuth: token expired":              CodeAuthRequired,   //nolint:misspell // stored error format
		"ECHEC : ErreurConnecteur: timeout":              CodeExternal,       //nolint:misspell // stored error format
		"ECHEC : ErreurEnvoiIncertain: x":                CodeWriteUncertain, //nolint:misspell // stored error format
		"ECHEC : boom":                                   "",                 //nolint:misspell // stored error format
		"ECHEC : Other: boom":                            "",                 //nolint:misspell // stored error format
		"ECHEC : auth_required (auth, exit 7, HTTP 401)": CodeAuthRequired,   //nolint:misspell // stored error format
		"ECHEC : write_uncertain (external, exit 4)":     CodeWriteUncertain, //nolint:misspell // stored error format
		"ECHEC : rate_limited (rate_limit, exit 8)":      CodeRateLimited,    //nolint:misspell // stored error format
		"ECHEC : nothing known (x)":                      "",                 //nolint:misspell // stored error format
		"":                                               "",
		"warnings: a":                                    "",
	} {
		if got := PassErrorCode(status); got != want {
			t.Errorf("PassErrorCode(%q) = %q, want %q", status, got, want)
		}
	}
	if got := ConnectorOfPassLabel("m365:teams"); got != "m365" {
		t.Errorf("ConnectorOfPassLabel = %q", got)
	}
}
