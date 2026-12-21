package core

import (
	"testing"
)

func TestIsPersonSealed(t *testing.T) {
	if IsPersonSealed("") {
		t.Error("IsPersonSealed(\"\"): empty value must not be sealed")
	}
	if !IsPersonSealed("2025-01-01T00:00:00Z") {
		t.Error("IsPersonSealed(\"2025-01-01T00:00:00Z\"): a sealed_at value means the person is sealed")
	}
	if !IsPersonSealed("whatever") {
		t.Error("IsPersonSealed(\"whatever\"): any non-empty value means sealed")
	}
}

func TestSealedPersonRefusals(t *testing.T) {
	tr, _ := NewTranslator("en")

	// sealed person → exactly one refusal
	refused := sealedPersonRefusals(true, tr)
	if len(refused) != 1 {
		t.Fatalf("sealedPersonRefusals(true): got %d refusal(s), want 1", len(refused))
	}
	if refused[0].Code != CodePersonSealed {
		t.Errorf("sealedPersonRefusals(true).Code: got %q, want %q", refused[0].Code, CodePersonSealed)
	}
	if refused[0].Reason != "This person is sealed: no message may be read, stored, or sent." {
		t.Errorf("sealedPersonRefusals(true).Reason: got %q", refused[0].Reason)
	}
	if refused[0].Rule != "personne.scelle_le" {
		t.Errorf("sealedPersonRefusals(true).Rule: got %q, want %q", refused[0].Rule, "personne.scelle_le")
	}

	// unsealed person → no refusal
	unrefused := sealedPersonRefusals(false, tr)
	if len(unrefused) != 0 {
		t.Errorf("sealedPersonRefusals(false): got %d refusal(s), want 0", len(unrefused))
	}
}

func TestChatSendSealedPersonWithMandate(t *testing.T) {
	tr, _ := NewTranslator("en")

	req := SendRequest{
		Mode:              SendMode{Send: SendProposal},
		TargetKind:        TargetChat,
		TargetSealed:      true,
		Now:               guardNow,
		Text:              "hello",
		Proposal:          ProposalDecision{Present: true, State: ProposalStateDecided},
		Approval:          verifiedApproval,
		Mandate:           standingMandate(nil),
		ForbiddenTerms:    []string{},
		UnreadAttachments: 0,
	}

	refusals := EvaluateSend(req, tr)
	if len(refusals) == 0 {
		t.Fatal("chat send to a sealed person with an active mandate must refuse")
	}
	if !refusalHas(refusals, CodePersonSealed) {
		t.Errorf("chat send to a sealed person must refuse %q, got %v", CodePersonSealed, refusalCodes(refusals))
	}
}

func TestChatSendUnsealedPersonUnaffected(t *testing.T) {
	tr, _ := NewTranslator("en")

	// without TargetSealed, the same request that previously had zero refusals stays zero
	req := SendRequest{
		Mode:              SendMode{Send: SendProposal},
		TargetKind:        TargetChat,
		Now:               guardNow,
		Text:              "hello",
		Proposal:          ProposalDecision{Present: true, State: ProposalStateDecided},
		Approval:          verifiedApproval,
		Members:           MemberEvidence{Reread: true, Seen: []string{"a@example.com", "b@example.com"}},
		ForbiddenTerms:    []string{},
		UnreadAttachments: 0,
	}
	refusals := EvaluateSend(req, tr)
	if len(refusals) != 0 {
		t.Errorf("chat send to an unsealed person: expected 0 refusals, got %v", refusalCodes(refusals))
	}
}

func TestMailSendSealedPerson(t *testing.T) {
	tr, _ := NewTranslator("en")

	req := MailSendRequest{
		Operation:         MailReply,
		Mode:              SendMode{Send: SendProposal},
		Proposal:          ProposalDecision{Present: true, State: ProposalStateDecided},
		Approval:          verifiedApproval,
		Recipients:        MailRecipients{To: []string{"person@example.com"}},
		Blocklist:         []string{},
		UnreadAttachments: 0,
		SealedRecipients:  []string{"person@example.com"},
	}

	refusals := EvaluateMailSend(req, tr)
	if len(refusals) == 0 {
		t.Fatal("mail send to a sealed recipient must refuse")
	}
	if !refusalHas(refusals, CodePersonSealed) {
		t.Errorf("mail send to a sealed recipient must refuse %q, got %v", CodePersonSealed, refusalCodes(refusals))
	}
}

func TestMailSendUnsealedPersonUnaffected(t *testing.T) {
	tr, _ := NewTranslator("en")

	req := MailSendRequest{
		Operation:         MailReply,
		Mode:              SendMode{Send: SendProposal},
		Proposal:          ProposalDecision{Present: true, State: ProposalStateDecided},
		Approval:          verifiedApproval,
		Recipients:        MailRecipients{To: []string{"person@example.com"}},
		Blocklist:         []string{},
		UnreadAttachments: 0,
	}

	refusals := EvaluateMailSend(req, tr)
	if len(refusals) != 0 {
		t.Errorf("mail send to an unsealed recipient: expected 0 refusals, got %v", refusalCodes(refusals))
	}
}

func TestReactionSealedPerson(t *testing.T) {
	tr, _ := NewTranslator("en")

	req := ActionRequest{
		Mode:         SendMode{Send: SendProposal},
		Approval:     verifiedApproval,
		Mandate:      standingMandate(nil),
		Now:          guardNow,
		TargetKind:   TargetChat,
		TargetSealed: true,
	}

	refusals := EvaluateReaction(req, tr)
	if len(refusals) == 0 {
		t.Fatal("reaction on a sealed person must refuse")
	}
	if !refusalHas(refusals, CodePersonSealed) {
		t.Errorf("reaction on a sealed person must refuse %q, got %v", CodePersonSealed, refusalCodes(refusals))
	}
}

func TestReactionUnsealedPersonUnaffected(t *testing.T) {
	tr, _ := NewTranslator("en")

	req := ActionRequest{
		Mode:         SendMode{Send: SendProposal},
		Approval:     verifiedApproval,
		Mandate:      standingMandate(nil),
		Now:          guardNow,
		TargetKind:   TargetChat,
		TargetSealed: false,
		Members:      MemberEvidence{Reread: true, Seen: []string{"a@example.com"}},
	}

	refusals := EvaluateReaction(req, tr)
	if len(refusals) != 0 {
		t.Errorf("reaction on an unsealed person: expected 0 refusals, got %v", refusalCodes(refusals))
	}
}

func TestFirstSendSealedPerson(t *testing.T) {
	tr, _ := NewTranslator("en")

	refused := FirstSendRefusals(FirstSendChecks{TargetSealed: true}, tr)
	if !refusalHas(refused, CodePersonSealed) {
		t.Errorf("first send to a sealed person must refuse %q, got %v", CodePersonSealed, refusalCodes(refused))
	}
	unrefused := FirstSendRefusals(FirstSendChecks{TargetSealed: false}, tr)
	if len(unrefused) != 0 {
		t.Errorf("first send to an unsealed person: expected 0 refusals, got %v", refusalCodes(unrefused))
	}
}

func TestMailSendSealedPersonCaseInsensitive(t *testing.T) {
	tr, _ := NewTranslator("en")

	req := MailSendRequest{
		Operation:        MailReply,
		Mode:             SendMode{Send: SendProposal},
		Proposal:         ProposalDecision{Present: true, State: ProposalStateDecided},
		Approval:         verifiedApproval,
		Recipients:       MailRecipients{Cc: []string{" Person@Example.COM "}},
		Blocklist:        []string{},
		SealedRecipients: []string{"person@example.com"},
	}
	refusals := EvaluateMailSend(req, tr)
	if !refusalHas(refusals, CodePersonSealed) {
		t.Errorf("case-insensitive cc mail to sealed recipient must refuse %q, got %v", CodePersonSealed, refusalCodes(refusals))
	}
}

func refusalHas(refusals []Refusal, code string) bool {
	for _, r := range refusals {
		if r.Code == code {
			return true
		}
	}
	return false
}
