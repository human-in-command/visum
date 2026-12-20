package core

import (
	"slices"
	"testing"
)

// agreedCheck is a send the owner agreed to word for word.
func agreedCheck(change func(*AgreementCheck)) AgreementCheck {
	c := AgreementCheck{
		Proposal: &AgreedProposal{State: ProposalStateDecided, Text: "See you on Friday", Recipients: "Ida, Lou"},
		Answer:   &OwnerAnswer{Answer: AnswerValidatedAsIs}, Approval: verifiedApproval,
		Text: "See you on Friday\r\n", Recipients: " Lou,Ida", MembersBound: true,
	}
	if change != nil {
		change(&c)
	}
	return c
}

func TestCheckAgreement(t *testing.T) {
	none := []string{AgreementGapApproval}
	for _, c := range []struct {
		name   string
		change func(*AgreementCheck)
		want   []string
	}{
		{"agreed", nil, nil},
		{"corrected text", func(c *AgreementCheck) {
			c.Answer = &OwnerAnswer{Answer: AnswerCorrected, FinalText: "On Monday"}
			c.Text = "On Monday"
		}, nil},
		{"recipients bound by the pre-flight", func(c *AgreementCheck) { c.Recipients, c.RecipientsBoundElsewhere = "", true }, nil},
		{"declared approval, verification off", func(c *AgreementCheck) { c.Approval, c.VerifyMode = declaredApproval, "none" }, nil},

		{"no proposal", func(c *AgreementCheck) { c.Proposal = nil }, none},
		{"no answer", func(c *AgreementCheck) { c.Answer = nil }, none},
		{"refused", func(c *AgreementCheck) { c.Answer.Answer = AnswerRefused }, none},
		{"another answer", func(c *AgreementCheck) { c.Answer.Answer = "later" }, none},
		{"still open", func(c *AgreementCheck) { c.Proposal.State = ProposalStateOpen }, none},
		{"already sent", func(c *AgreementCheck) { c.Proposal.State = ProposalStateSent }, none},
		{"no approval", func(c *AgreementCheck) { c.Approval = ApprovalEvidence{} }, none},
		{"declared approval, notes", func(c *AgreementCheck) { c.Approval, c.VerifyMode = declaredApproval, "notes" }, none},
		{"another text", func(c *AgreementCheck) { c.Text = "See you on friday" }, []string{AgreementGapText}},
		{"the text before the correction", func(c *AgreementCheck) { c.Answer = &OwnerAnswer{Answer: AnswerCorrected, FinalText: "On Monday"} }, []string{AgreementGapText}},
		{"one more recipient", func(c *AgreementCheck) { c.Recipients = "Ida, Lou, Eve" }, []string{AgreementGapRecipients}},
		{"the same name twice", func(c *AgreementCheck) { c.Recipients = "Ida, Lou, Lou" }, []string{AgreementGapRecipients}},
		{"no recipient", func(c *AgreementCheck) { c.Recipients = "" }, []string{AgreementGapRecipients}},
		{"an image added", func(c *AgreementCheck) { c.Additions = true }, []string{AgreementGapAdditions}},
		{"members nobody confirmed", func(c *AgreementCheck) { c.MembersBound = false }, []string{AgreementGapMembers}},
		{"all the gaps", func(c *AgreementCheck) { c.Text, c.Recipients, c.Additions, c.MembersBound = "", "", true, false },
			[]string{AgreementGapText, AgreementGapRecipients, AgreementGapAdditions, AgreementGapMembers}},
	} {
		got := CheckAgreement(agreedCheck(c.change))
		if !got.Checked || !slices.Equal(got.Gaps, c.want) || got.Covers() != (len(c.want) == 0) {
			t.Errorf("%s: %+v, want the gaps %q", c.name, got, c.want)
		}
	}
	if (OwnerAgreement{}).Covers() || CheckAgreement(AgreementCheck{}).Covers() {
		t.Error("an agreement nobody looked for covers a send")
	}
}

func TestCheckMailApproval(t *testing.T) {
	for _, c := range []struct {
		name     string
		approval ApprovalEvidence
		verify   string
		want     bool
	}{
		{"verified", verifiedApproval, "", true},
		{"declared, verification off", declaredApproval, "none", true},
		{"declared, bridge", declaredApproval, "bridge", false},
		{"declared, no mode", declaredApproval, "", false},
		{"none", ApprovalEvidence{}, "none", false},
	} {
		if got := CheckMailApproval(c.approval, c.verify); got.Covers() != c.want {
			t.Errorf("%s: %+v, want %v", c.name, got, c.want)
		}
	}
}

func TestMayAwaitAgreement(t *testing.T) {
	for _, c := range []struct {
		action, send, operation string
		want                    bool
	}{
		{PreflightActionMessage, SendProposal, "", true},
		{PreflightActionMessage, SendAuto, "", true},
		{PreflightActionMail, SendProposal, MailReply, true},
		{PreflightActionMail, SendProposal, MailCreate, true},
		{PreflightActionMail, SendProposal, MailForward, true},
		{PreflightActionMail, SendProposal, "", false},
		{PreflightActionMessage, SendNever, "", false},
		{PreflightActionMessage, "", "", true}, // Python only refuses the mode never
		{PreflightActionMessage, "unknown", "", true},
		{PreflightActionMail, SendNever, MailReply, false},
		{PreflightActionReaction, SendProposal, "", false},
		{PreflightActionAgenda, SendAuto, "", false},
		{"", SendAuto, "", false},
	} {
		if got := MayAwaitAgreement(c.action, c.send, c.operation); got != c.want {
			t.Errorf("MayAwaitAgreement(%q, %q, %q) = %v, want %v", c.action, c.send, c.operation, got, c.want)
		}
	}
}

func TestAgreementAlert(t *testing.T) {
	tr := mustTranslator(t, "en")
	const message = "this text commits the owner: it will only be sent with their agreement on these exact words, once. " +
		"`visum propose`, show them the card, then `visum proposal decide ID --answer validated_as_is --approval \"…\"`"
	for _, c := range []struct {
		name string
		mail *DeclaredMail
		want string
	}{
		{"message", nil, message},
		{"reply to the sender", &DeclaredMail{Operation: MailReply, MessageID: ptr(int64(7))}, message},
		{"reply to others", &DeclaredMail{Operation: MailReply, MessageID: ptr(int64(7)), BeyondProposal: true}, message +
			" This reply does not go to the sender alone, or carries files: also ask for their approval of that, then send with both: " +
			"`visum mail reply --message 7 --proposal ID --approval \"…\" --preflight PF-N`"},
		{"new mail", &DeclaredMail{Operation: MailCreate}, "This does not go through a proposal (a proposal answers an email): once the owner " +
			"has agreed to this exact text and these recipients, send with `visum mail create … --approval \"…\" --preflight PF-N`"},
	} {
		got := AgreementAlert(c.mail, tr)
		if got.Text != c.want || got.Severity != AlertAttention || got.Blocks() {
			t.Errorf("%s: %+v, want %q", c.name, got, c.want)
		}
	}
	checkSentence(t, "reminder", CommitmentReminder(tr))
}
