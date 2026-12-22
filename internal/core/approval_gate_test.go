package core

import (
	"errors"
	"strings"
	"testing"
)

func approvalTestTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// firstRefusal answers the code and reason of a refusal error, failing on any other error.
func firstRefusal(t *testing.T, err error) (string, string) {
	t.Helper()
	var refusals *RefusalsError
	if !errors.As(err, &refusals) || len(refusals.Refusals) == 0 {
		t.Fatalf("expected a refusal, got %v", err)
	}
	return refusals.Refusals[0].Code, refusals.Refusals[0].Reason
}

func TestApprovalVerifyModeDefaultsAndRefusesUnknownValues(t *testing.T) {
	tr := approvalTestTranslator(t)
	for raw, want := range map[string]string{"": "none", "none": "none", " Notes ": "notes", "BRIDGE": "bridge"} {
		got, err := ApprovalVerifyMode(raw, tr)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
	for _, raw := range []string{" ", "yes", "verify", "nóne", "\u0130"} {
		_, err := ApprovalVerifyMode(raw, tr)
		var app *AppError
		if !errors.As(err, &app) || app.Code != "config_invalid" || ExitCode(app.Code) != 2 {
			t.Errorf("%q must be a configuration error, got %v", raw, err)
		}
	}
}

func TestNotificationModeRefusesTheRemovedSpellingAndUnknownValues(t *testing.T) {
	tr := approvalTestTranslator(t)
	if mode, err := ResolveNotificationMode("", true, tr); err != nil || mode != "notes" {
		t.Fatalf("default with Microsoft 365: %q %v", mode, err)
	}
	_, err := ResolveNotificationMode("commande", true, tr) //nolint:misspell // the removed French spelling
	if err == nil || !strings.Contains(err.Error(), "'command'") {
		t.Fatalf("removed spelling: %v", err)
	}
	if _, err := ResolveNotificationMode("pigeon", true, tr); err == nil {
		t.Fatal("an unknown mode is refused")
	}
}

func TestDeclaredApprovalRefusesAbsentAndBlankTexts(t *testing.T) {
	tr := approvalTestTranslator(t)
	for _, ref := range []*string{nil, strPtr(""), strPtr("   "), strPtr("\t\u00a0\u3000\x1f")} {
		_, err := DeclaredApprovalText(ref, tr)
		code, _ := firstRefusal(t, err)
		if code != CodeApprovalMissing || ExitCode(code) != 3 {
			t.Errorf("blank approval: %q", code)
		}
	}
	text, err := DeclaredApprovalText(strPtr("  oral, 07/12 "), tr)
	if err != nil || text != "  oral, 07/12 " {
		t.Fatalf("a declared text is kept as given: %q %v", text, err)
	}
}

func TestPlanApprovalNoneDeclares(t *testing.T) {
	tr := approvalTestTranslator(t)
	plan, err := PlanApproval("", "", strPtr("thread 3 msg 4"), tr)
	if err != nil || plan.Step != ApprovalDeclare || plan.Text != "thread 3 msg 4" {
		t.Fatalf("%+v %v", plan, err)
	}
	if _, err := PlanApproval("bogus", "", strPtr("x"), tr); err == nil {
		t.Fatal("the configuration error comes first")
	}
}

func TestPlanApprovalNotesModeRefusesThreadsAndFreeTexts(t *testing.T) {
	tr := approvalTestTranslator(t)
	plan, err := PlanApproval("notes", "", strPtr("notes 42"), tr)
	if err != nil || plan.Step != ApprovalCheckNotes || plan.NotesID != "42" {
		t.Fatalf("%+v %v", plan, err)
	}
	cases := map[string]string{
		"thread 3 msg 4":                    CodeApprovalOutsideMode,
		"3/4":                               CodeApprovalOutsideMode,
		"oral, 07/12":                       CodeApprovalMissing,
		"":                                  CodeApprovalMissing,
		"notes ٤٢":                          CodeApprovalMissing,
		"thread 99999999999999999999 msg 1": CodeApprovalMissing,
	}
	for ref, want := range cases {
		_, err := PlanApproval("notes", "bridge", strPtr(ref), tr)
		if code, _ := firstRefusal(t, err); code != want {
			t.Errorf("%q: %q, want %q", ref, code, want)
		}
	}
	_, err = PlanApproval("notes", "", nil, tr)
	if code, _ := firstRefusal(t, err); code != CodeApprovalMissing {
		t.Errorf("absent: %q", code)
	}
}

func TestPlanApprovalBridgeModeNeedsAConfiguredBridge(t *testing.T) {
	tr := approvalTestTranslator(t)
	_, err := PlanApproval("bridge", "notes", strPtr(" thread 3 msg 4 "), tr)
	code, reason := firstRefusal(t, err)
	if code != CodeApprovalOutsideMode || !strings.Contains(reason, `"thread 3 msg 4"`) || !strings.Contains(reason, "mode = notes") {
		t.Fatalf("%q %q", code, reason)
	}
	if _, err := PlanApproval("bridge", "commande", strPtr("thread 3 msg 4"), tr); err == nil { //nolint:misspell // the removed spelling
		t.Fatal("a bad notification mode is a configuration error")
	}
	plan, err := PlanApproval("bridge", "bridge", strPtr("fil 12 msg 4"), tr) //nolint:misspell // French spelling of the reference
	if err != nil || plan.Step != ApprovalAskBridge || plan.Thread != 12 || plan.Message != 4 {
		t.Fatalf("%+v %v", plan, err)
	}
	plan, err = PlanApproval("bridge", "bridge", strPtr("notes 7"), tr)
	if err != nil || plan.Step != ApprovalCheckNotes {
		t.Fatalf("a notes reference never needs the bridge: %+v %v", plan, err)
	}
}

func TestApprovalStatusRefusal(t *testing.T) {
	tr := approvalTestTranslator(t)
	if _, _, refused := ApprovalStatusRefusal(ApprovalStatusVerified, "", "", tr); refused {
		t.Fatal("a verified status is no refusal")
	}
	code, reason, _ := ApprovalStatusRefusal(ApprovalStatusWrongAuthor, "", "owner", tr)
	if code != CodeWrongAuthor || !strings.Contains(reason, "author: ?") {
		t.Fatalf("%q %q", code, reason)
	}
	for _, status := range []string{ApprovalStatusNotFound, ApprovalStatusUnverified, "weird"} {
		if code, _, refused := ApprovalStatusRefusal(status, "", "", tr); !refused || code != CodeApprovalUnverified {
			t.Errorf("%q: %q", status, code)
		}
	}
}

func TestWrongAuthorFixFollowsTheMode(t *testing.T) {
	tr := approvalTestTranslator(t)
	bridge := WrongAuthorFix(true, tr)
	if !strings.Contains(bridge, `"thread N msg M"`) || strings.Contains(bridge, "notes <id>") {
		t.Errorf("bridge fix: %q", bridge)
	}
	notes := WrongAuthorFix(false, tr)
	if !strings.Contains(notes, `"notes <id>"`) || strings.Contains(notes, "thread N msg M") {
		t.Errorf("notes fix: %q", notes)
	}
	fr, err := NewTranslator("fr")
	if err != nil {
		t.Fatal(err)
	}
	if got := WrongAuthorFix(true, fr); !strings.Contains(got, "fil N msg M") { //nolint:misspell // French label
		t.Errorf("French bridge fix: %q", got)
	}
	if got := WrongAuthorFix(false, fr); !strings.Contains(got, "notes <id>") {
		t.Errorf("French notes fix: %q", got)
	}
}

func TestNotesApprovalRefusalCodes(t *testing.T) {
	tr := approvalTestTranslator(t)
	missing := VerifyNotesApproval(nil, tr)
	code, reason := firstRefusal(t, NotesApprovalRefusal(missing, "42", tr))
	if code != CodeApprovalUnverified || !strings.HasPrefix(reason, `approval "notes 42" refused: `) {
		t.Fatalf("%q %q", code, reason)
	}
	var refusals *RefusalsError
	if err := NotesApprovalRefusal(missing, "42", tr); errors.As(err, &refusals) && refusals.Refusals[0].Fix != nil {
		t.Errorf("a missing notes message keeps the catalogue fix: %q", *refusals.Refusals[0].Fix)
	}
	marked := VerifyNotesApproval(&NotesMessage{ChannelType: ChannelNotes, FromOwner: true, Text: "🤖 Assistant: hi"}, tr)
	if code, _ := firstRefusal(t, NotesApprovalRefusal(marked, "42", tr)); code != CodeWrongAuthor {
		t.Fatalf("marked: %q", code)
	}
	err := NotesApprovalRefusal(marked, "42", tr)
	if !errors.As(err, &refusals) || refusals.Refusals[0].Fix == nil ||
		!strings.Contains(*refusals.Refusals[0].Fix, `"notes <id>"`) || strings.Contains(*refusals.Refusals[0].Fix, "thread N msg M") {
		t.Errorf("the notes refusal carries the notes fix: %v", err)
	}
}

func TestApprovalLabel(t *testing.T) {
	tr := approvalTestTranslator(t)
	cases := []struct {
		row  ApprovalRow
		want string
	}{
		{ApprovalRow{Source: ApprovalSourceDeclared, Citation: strPtr("oral")}, "declared: oral"},
		{ApprovalRow{Source: ApprovalSourceNotes, Message: 9, ExternalRef: strPtr("1234567890123")}, "notes 1234567890123"},
		{ApprovalRow{Source: ApprovalSourceNotes, Message: 9, ExternalRef: strPtr("")}, "notes 9"},
		{ApprovalRow{Source: ApprovalSourceBridge, Thread: 3, Message: 4}, "thread 3 msg 4"},
	}
	for _, c := range cases {
		if got := ApprovalLabel(c.row, tr); got != c.want {
			t.Errorf("%+v: %q", c.row, got)
		}
	}
	fr, _ := NewTranslator("fr")
	if got := ApprovalLabel(ApprovalRow{Source: ApprovalSourceBridge, Thread: 12, Message: 4}, fr); got != "fil 12 msg 4" { //nolint:misspell // French label
		t.Errorf("French label: %q", got)
	}
}

func TestApprovalDecisionAndOverrideRefusals(t *testing.T) {
	tr := approvalTestTranslator(t)
	declared := ApprovalRow{Source: ApprovalSourceDeclared}
	if got := ApprovalDecisionRefusals(declared, "12", false, "2026-12-01T10:00:00Z", tr); len(got) != 0 {
		t.Fatalf("declared, unused: %+v", got)
	}
	if got := ApprovalDecisionRefusals(declared, "12", true, "x", tr); len(got) != 1 || got[0].Code != CodeApprovalAlreadyUsed {
		t.Fatalf("declared, used: %+v", got)
	}
	bridge := ApprovalRow{Source: ApprovalSourceBridge, Thread: 5, SaidAt: strPtr("2026-12-01T11:00:00Z")}
	got := ApprovalDecisionRefusals(bridge, "12", true, "2026-12-01T10:00:00Z", tr)
	if len(got) != 2 || got[0].Code != CodeApprovalOutsideThread || got[1].Code != CodeApprovalAlreadyUsed {
		t.Fatalf("off thread: %+v", got)
	}
	notes := ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strPtr("2026-12-01T10:00:00Z")}
	got = ApprovalDecisionRefusals(notes, "12", false, "2026-12-01T10:00:00Z", tr)
	if len(got) != 1 || got[0].Code != CodeApprovalPredates || !strings.Contains(got[0].Reason, "notes chat") {
		t.Fatalf("not later: %+v", got)
	}
	notes.SaidAt = nil
	if got = ApprovalDecisionRefusals(notes, "12", false, "2026-12-01T10:00:00Z", tr); len(got) != 1 || !strings.Contains(got[0].Reason, "(notes chat, ?)") {
		t.Fatalf("no instant proves nothing: %+v", got)
	}
	notes.SaidAt = strPtr("2026-12-01T10:00:01Z")
	if got = ApprovalDecisionRefusals(notes, "12", false, "2026-12-01T10:00:00Z", tr); len(got) != 0 {
		t.Fatalf("later: %+v", got)
	}
	if got = ApprovalOverrideRefusals(bridge, "5", false, tr); len(got) != 0 {
		t.Fatalf("override in thread: %+v", got)
	}
	if got = ApprovalOverrideRefusals(bridge, "6", true, tr); len(got) != 2 || !got[0].RuleFirst || !got[1].RuleFirst {
		t.Fatalf("override off thread and used, rule before reason: %+v", got)
	}
}
