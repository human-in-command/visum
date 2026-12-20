package core

import (
	"errors"
	"testing"
)

func strRef(s string) *string { return &s }

func decisionCodes(refusals []Refusal) []string {
	codes := []string{}
	for _, r := range refusals {
		codes = append(codes, r.Code)
	}
	return codes
}

func TestApprovalDecisionRefusalsOfAVerifiedApproval(t *testing.T) {
	tr := approvalTestTranslator(t)
	question := "2026-10-20T10:00:00Z"
	after, before := strRef("2026-10-20T10:00:01Z"), strRef("2026-10-20T09:59:59Z")
	cases := []struct {
		name  string
		row   ApprovalRow
		used  bool
		codes []string
	}{
		{"notes after the question", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: after}, false, []string{}},
		{"notes before the question", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: before}, false, []string{CodeApprovalPredates}},
		{"notes at the very instant of the question", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef(question)}, false,
			[]string{CodeApprovalPredates}},
		{"notes without a date", ApprovalRow{Source: ApprovalSourceNotes}, false, []string{CodeApprovalPredates}},
		{"notes with an unreadable date", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: strRef("yesterday")}, false,
			[]string{CodeApprovalPredates}},
		{"bridge from the owner's thread, after", ApprovalRow{Source: ApprovalSourceBridge, Thread: 42, SaidAt: after}, false, []string{}},
		{"bridge from another thread", ApprovalRow{Source: ApprovalSourceBridge, Thread: 7, SaidAt: after}, false,
			[]string{CodeApprovalOutsideThread}},
		{"bridge from the owner's thread, before", ApprovalRow{Source: ApprovalSourceBridge, Thread: 42, SaidAt: before}, false,
			[]string{CodeApprovalPredates}},
		{"bridge from another thread and before: the thread is the refusal", ApprovalRow{Source: ApprovalSourceBridge, Thread: 7, SaidAt: before}, false,
			[]string{CodeApprovalOutsideThread}},
		{"notes already used", ApprovalRow{Source: ApprovalSourceNotes, SaidAt: after}, true, []string{CodeApprovalAlreadyUsed}},
		{"bridge before and already used", ApprovalRow{Source: ApprovalSourceBridge, Thread: 42, SaidAt: before}, true,
			[]string{CodeApprovalPredates, CodeApprovalAlreadyUsed}},
	}
	for _, c := range cases {
		got := decisionCodes(ApprovalDecisionRefusals(c.row, "42", c.used, question, tr))
		if len(got) != len(c.codes) {
			t.Errorf("%s: want %v, got %v", c.name, c.codes, got)
			continue
		}
		for i := range got {
			if got[i] != c.codes[i] {
				t.Errorf("%s: want %v, got %v", c.name, c.codes, got)
			}
		}
	}
}

func TestApprovalDecisionRefusalsOfADeclaredApproval(t *testing.T) {
	tr := approvalTestTranslator(t)
	declared := ApprovalRow{Source: ApprovalSourceDeclared, Thread: ApprovalThreadDeclared}
	if got := ApprovalDecisionRefusals(declared, "None", false, "2026-10-20T10:00:00Z", tr); len(got) != 0 {
		t.Fatalf("a declared approval has no thread and no date to check: %v", got)
	}
	got := decisionCodes(ApprovalDecisionRefusals(declared, "None", true, "2026-10-20T10:00:00Z", tr))
	if len(got) != 1 || got[0] != CodeApprovalAlreadyUsed {
		t.Fatalf("a declared approval is refused once used: %v", got)
	}
}

func TestProposalDecidableOnlyWhenOpenAndAskedToTheOwner(t *testing.T) {
	if !ProposalDecidable("ouverte", "propose") {
		t.Fatal("an open proposal asked to the owner can be answered")
	}
	for _, c := range [][2]string{{"decidee", "propose"}, {"envoyee", "envoye"}, {"abandonnee", "propose"},
		{"ouverte", "rien"}, {"ouverte", "envoye"}, {"", ""}} {
		if ProposalDecidable(c[0], c[1]) {
			t.Errorf("state %q, action %q must not be answered", c[0], c[1])
		}
	}
}

func TestDecisionTextRefusals(t *testing.T) {
	tr := approvalTestTranslator(t)
	proposed := strRef("Hello,\nbest")
	for _, c := range []struct{ answer, final string }{
		{AnswerCorrected, ""}, {AnswerCorrected, " \u3000 "}, {AnswerValidatedAsIs, "Another text"},
	} {
		_, err := DecisionText(c.answer, proposed, c.final, tr)
		var app *AppError
		if !errors.As(err, &app) || app.Code != "usage" {
			t.Errorf("%q with %q must be a usage error, got %v", c.answer, c.final, err)
		}
	}
}

func TestDecisionTextAuthorizesWhatWasAnswered(t *testing.T) {
	tr := approvalTestTranslator(t)
	proposed := strRef("Hello,\nbest")
	got, err := DecisionText(AnswerValidatedAsIs, proposed, " Hello,\r\nbest\n", tr)
	if err != nil || got != proposed {
		t.Fatalf("the same text, blanks and line ends aside, is a validation of the proposed text: %v %v", got, err)
	}
	if got, err := DecisionText(AnswerValidatedAsIs, nil, "", tr); err != nil || got != nil {
		t.Fatalf("nothing proposed, nothing authorized: %v %v", got, err)
	}
	if got, err := DecisionText(AnswerCorrected, proposed, "  New text ", tr); err != nil || got == nil || *got != "New text" {
		t.Fatalf("a correction authorizes the stripped final text: %v %v", got, err)
	}
	if got, err := DecisionText(AnswerRefused, proposed, "", tr); err != nil || got != nil {
		t.Fatalf("a refusal authorizes no text: %v %v", got, err)
	}
}

func TestDecisionSettlementOnlyForNegativeAnswers(t *testing.T) {
	closed, ok := DecisionSettlement(AnswerNoFollowUp)
	if !ok || closed.Status != "clos" || closed.Code != ReasonProposalNoFollowUp {
		t.Fatalf("no follow-up closes the messages: %+v %v", closed, ok)
	}
	back, ok := DecisionSettlement(AnswerRefused)
	if !ok || back.Status != "a_repondre" || back.Code != ReasonProposalRefused {
		t.Fatalf("a refusal puts them back to handle: %+v %v", back, ok)
	}
	for _, answer := range []string{AnswerValidatedAsIs, AnswerCorrected, ""} {
		if _, ok := DecisionSettlement(answer); ok {
			t.Errorf("%q settles no message", answer)
		}
	}
	if got := SettlementReason(ReasonProposalRefused, 12); got != "proposal_refused #12" {
		t.Fatalf("the reason carries the proposal: %q", got)
	}
}

func TestLaterInstant(t *testing.T) {
	got, err := LaterInstant("2026-10-20T10:00:00Z", "2026-10-21T10:00:00Z")
	if err != nil || got != "2026-10-21T10:00:00Z" {
		t.Fatalf("the later one: %q %v", got, err)
	}
	if got, _ := LaterInstant("2026-10-22T10:00:00Z", ""); got != "2026-10-22T10:00:00Z" {
		t.Fatalf("an empty instant is left out: %q", got)
	}
	if got, _ := LaterInstant("2026-10-22T10:00:00Z", "2026-10-21T10:00:00Z"); got != "2026-10-22T10:00:00Z" {
		t.Fatalf("the creation stands when it is the later: %q", got)
	}
	if _, err := LaterInstant("", ""); err == nil {
		t.Fatal("no instant at all is an error")
	}
	if _, err := LaterInstant("soon", "2026-10-21T10:00:00Z"); err == nil {
		t.Fatal("an unreadable instant is an error")
	}
}

func TestRequiredSettingRefusesAnAbsentValue(t *testing.T) {
	tr := approvalTestTranslator(t)
	for _, raw := range []string{"", "  ", "\u3000"} {
		_, err := RequiredSetting(raw, "bridge", "owner_channel", "/conf/assistant.ini", tr)
		var app *AppError
		if !errors.As(err, &app) || app.Code != "config_invalid" || ExitCode(app.Code) != 2 {
			t.Errorf("%q must be a configuration error, got %v", raw, err)
		}
	}
	if got, err := RequiredSetting(" 42 ", "bridge", "owner_channel", "x", tr); err != nil || got != "42" {
		t.Fatalf("a set value is stripped: %q %v", got, err)
	}
}
