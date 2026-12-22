package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestCollectScopeAndPassModeHelpers(t *testing.T) {
	if got := collectScopeFromPass(core.PassOptions{TeamsOnly: true}, true); got != core.CollectAll {
		t.Errorf("seed must force CollectAll: got %q", got)
	}
	if got := collectScopeFromPass(core.PassOptions{TeamsOnly: true}, false); got != core.CollectChats {
		t.Errorf("TeamsOnly scope: got %q", got)
	}
	if got := collectScopeFromPass(core.PassOptions{NotesOnly: true}, false); got != core.CollectNotes {
		t.Errorf("NotesOnly scope: got %q", got)
	}
	if got := collectScopeFromPass(core.PassOptions{WithoutTeams: true}, false); got != core.CollectWithoutTeams {
		t.Errorf("WithoutTeams scope: got %q", got)
	}
	if got := normalizedPassMode(PassConfig{Mode: "reel", DryRun: true}); got != "a_sec" { //nolint:misspell // stored mode
		t.Errorf("dry-run mode: got %q", got)
	}
	if got := normalizedPassMode(PassConfig{Mode: "ombre"}); got != "ombre" { //nolint:misspell // stored mode
		t.Errorf("shadow mode: got %q", got)
	}
	if got := normalizedPassMode(PassConfig{}); got != "reel" { //nolint:misspell // stored mode
		t.Errorf("default mode: got %q", got)
	}
}

func TestFormatPassOutcomeErrorAndNoteCursorEntry(t *testing.T) {
	if got := formatPassOutcomeError("boom", []string{"ignored"}); got != "ECHEC : boom" { //nolint:misspell // stored error prefix
		t.Errorf("pass error must win over warnings: got %q", got)
	}
	if got := formatPassOutcomeError("", []string{"warn 1"}); got != "avertissements : warn 1" { //nolint:misspell // stored warning prefix
		t.Errorf("warnings error text: got %q", got)
	}
	if got := formatPassOutcomeError("", nil); got != "" {
		t.Errorf("clean pass error text must be empty: got %q", got)
	}

	cursors := core.ConnectorCursors{
		"notes": json.RawMessage(`{"48:notes":["2026-10-16T09:00:00Z","m1"]}`),
	}
	got := noteCursorEntry(cursors, "48:notes")
	if string(got) != `["2026-10-16T09:00:00Z","m1"]` {
		t.Errorf("noteCursorEntry: got %s", got)
	}
	if noteCursorEntry(cursors, "missing") != nil {
		t.Error("missing note ref must return nil")
	}
}

func TestWindowElapsedAndMergeConversationTurn(t *testing.T) {
	cfg := PassConfig{WindowStartHour: 8, WindowEndHour: 19, WindowWeekdaysOnly: true, Location: time.UTC}
	// 2026-10-16 is Friday 10:00 UTC (inside) and 2026-10-17 is Saturday 10:00 UTC (outside).
	if !isInDefaultWindow("2026-10-16T10:00:00Z", cfg) {
		t.Error("Friday 10:00 UTC should be inside 8-19 weekdays window")
	}
	if isInDefaultWindow("2026-10-17T10:00:00Z", cfg) {
		t.Error("Saturday 10:00 UTC should be outside weekdays-only window")
	}
	if got := elapsedSeconds("2026-10-16T10:00:00Z", "2026-10-16T10:01:30Z"); got != 90 {
		t.Errorf("elapsedSeconds: got %v, want 90", got)
	}

	report := &PassReport{
		PassID:   7,
		Messages: IngestCounts{Inserted: 2},
		Wakeups:  []WakeupReportLine{{WakeupID: 1}},
		Signals:  []SignalOutcome{{WakeupID: 1, OK: true}},
		HotChats: 1,
	}
	mergeConversationTurn(report, turnResult{
		Out: batchTxOutput{
			Counts:    IngestCounts{Inserted: 3},
			Wakeups:   []WakeupReportLine{{WakeupID: 2}},
			Postponed: []PostponedSummary{{ChannelID: 9, Messages: 1}},
			HotChats:  2,
		},
		Signals: []SignalOutcome{{WakeupID: 2, OK: true}},
	})
	if report.ConversationTurns != 1 || report.Messages.Inserted != 5 || report.HotChats != 2 {
		t.Errorf("mergeConversationTurn counts: %+v", report)
	}
	if len(report.Wakeups) != 2 || len(report.Signals) != 2 || len(report.Postponed) != 1 {
		t.Errorf("mergeConversationTurn slices: %+v", report)
	}
	if !reflect.DeepEqual(extractInitialSorted(map[string]bool{"b": true, "a": true}), []string{"a", "b"}) {
		t.Error("initial sections sorting helper failed")
	}
}

func extractInitialSorted(m map[string]bool) []string {
	r := buildPassReport(batchTxOutput{}, PassConfig{}, "", nil, true, m, nil)
	return r.InitialSections
}

func TestFormatConnectorErrorStoresTheCodeNeverTheReason(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantClass string
		wantMsg   string
	}{
		{
			name:      "auth_required",
			err:       &core.ConnectorError{Code: core.CodeAuthRequired, Status: 401, Reason: "HTTP 401 error from http://127.0.0.1:3000/chats"},
			wantClass: "ErreurAuth", //nolint:misspell // Python exception class name the history report keeps
			wantMsg:   "auth_required (auth, exit 7, HTTP 401)",
		},
		{
			name:      "wrapped_write_uncertain",
			err:       fmt.Errorf("send: %w", &core.ConnectorError{Code: core.CodeWriteUncertain, Reason: "timeout"}),
			wantClass: "ErreurEnvoiIncertain", //nolint:misspell // Python exception class name the history report keeps
			wantMsg:   "write_uncertain (external, exit 4)",
		},
		{
			name:      "external_connector_error",
			err:       &core.ConnectorError{Code: core.CodeExternal, Reason: "network error reaching http://127.0.0.1:3000 (refused)"},
			wantClass: "ErreurConnecteur", //nolint:misspell // Python exception class name the history report keeps
			wantMsg:   "external (external, exit 4)",
		},
		{
			name:      "app_error",
			err:       &core.AppError{Code: "channel_not_found", Reason: "missing"},
			wantClass: "channel_not_found",
			wantMsg:   core.PassFailureText("channel_not_found", 0),
		},
		{
			name:      "plain_error",
			err:       errors.New("dial tcp imap.example.com:993: refused"),
			wantClass: "error",
			wantMsg:   "external (external, exit 4)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := failureName(tc.err); got != tc.wantClass {
				t.Errorf("failureName = %q, want %q", got, tc.wantClass)
			}
			got := formatConnectorError(tc.err)
			if got != tc.wantMsg {
				t.Errorf("formatConnectorError = %q, want %q", got, tc.wantMsg)
			}
			if strings.Contains(got, "http") || strings.Contains(got, "example.com") {
				t.Errorf("the stored failure quotes its reason: %q", got)
			}
			if code := core.PassErrorCode(core.FormatPassError(got)); code == "" {
				t.Errorf("the stored failure %q gives no code back", got)
			}
		})
	}
}
