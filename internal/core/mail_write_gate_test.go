package core

import (
	"strings"
	"testing"
)

func TestEvaluateMailSend(t *testing.T) {
	asIs, refused := strPtr(AnswerValidatedAsIs), strPtr(AnswerRefused)
	decided := ProposalDecision{Present: true, State: ProposalStateDecided, Answer: asIs}
	good := MailSendRequest{Operation: MailReply, Mode: SendMode{Send: SendProposal}, Proposal: decided, Approval: verifiedApproval, Recipients: oneRecipient}
	for _, c := range []struct {
		name   string
		change func(*MailSendRequest)
		want   []string
	}{
		{"decided proposal", func(*MailSendRequest) {}, nil},
		{"approval alone", func(r *MailSendRequest) { r.Operation, r.Proposal = MailCreate, ProposalDecision{} }, nil},
		{"automatic mode, decided", func(r *MailSendRequest) { r.Mode.Send = SendAuto }, nil},
		{"declared approval, verification off", func(r *MailSendRequest) { r.Approval, r.VerifyMode = declaredApproval, "none" }, nil},
		{"blind copy the connector sets", func(r *MailSendRequest) { r.Recipients, r.BlindCopySupported = allRoles, true }, nil},
		{"reply that leaves files unread", func(r *MailSendRequest) { r.UnreadAttachments = 2 }, nil},

		{"mode never", func(r *MailSendRequest) { r.Mode.Send = SendNever }, []string{CodeModeNever}},
		{"no mode", func(r *MailSendRequest) { r.Mode.Send = "" }, []string{CodeUnknownMode}},
		{"unknown operation", func(r *MailSendRequest) { r.Operation = "envoyer" }, []string{CodeInvalidRecipients}},
		{"nobody decided", func(r *MailSendRequest) { r.Proposal, r.Approval = ProposalDecision{}, ApprovalEvidence{} }, []string{CodeProposalMissing}},
		{"nobody decided, automatic mode", func(r *MailSendRequest) {
			r.Proposal, r.Approval, r.Mode.Send = ProposalDecision{}, ApprovalEvidence{}, SendAuto
		}, []string{CodeAutoMailForbidden, CodeProposalMissing}},
		{"the same, kill switch set", func(r *MailSendRequest) {
			r.Proposal, r.Approval, r.Mode.Send, r.AutoSuspended = ProposalDecision{}, ApprovalEvidence{}, SendAuto, true
		}, []string{CodeAutoMailForbidden, CodeAutoSuspended, CodeProposalMissing}},
		{"proposal still open", func(r *MailSendRequest) { r.Proposal.State, r.Proposal.Answer = ProposalStateOpen, nil }, []string{CodeProposalNotValidated}},
		{"proposal refused", func(r *MailSendRequest) { r.Proposal.Answer = refused }, []string{CodeProposalNotValidated}},
		{"proposal without an approval", func(r *MailSendRequest) { r.Approval = ApprovalEvidence{} }, []string{CodeProposalNotValidated, CodeApprovalUnverified}},
		{"approval nobody verified", func(r *MailSendRequest) { r.Proposal, r.Approval = ProposalDecision{}, declaredApproval }, []string{CodeApprovalUnverified}},
		{"approval that was refused", func(r *MailSendRequest) {
			r.ApprovalRefusals = []Refusal{{Code: CodeApprovalAlreadyUsed, Reason: "used", Rule: "parole"}}
		}, []string{CodeApprovalAlreadyUsed}},

		{"no recipient", func(r *MailSendRequest) { r.Recipients = MailRecipients{} }, []string{CodeRecipientMissing}},
		{"a copy alone", func(r *MailSendRequest) { r.Recipients = MailRecipients{Cc: []string{"ida@example.com"}} }, []string{CodeRecipientMissing}},
		{"address that does not read", func(r *MailSendRequest) { r.Recipients.Cc = []string{"nope"} }, []string{CodeInvalidRecipients}},
		{"blocked address", func(r *MailSendRequest) { r.Blocklist = []string{"@example.com"} }, []string{CodeRecipientForbidden}},
		{"blind copy nobody sets", func(r *MailSendRequest) { r.Recipients.Bcc = []string{"lou@example.org"} }, []string{CodeBlindCopy}},
		{"forward that leaves files unread", func(r *MailSendRequest) { r.Operation, r.UnreadAttachments = MailForward, 1 }, []string{CodeAttachmentsUnread}},
		{"forward with a count that makes no sense", func(r *MailSendRequest) { r.Operation, r.UnreadAttachments = MailForward, -1 }, []string{CodeAttachmentsUnread}},
		{"nothing filled in", func(r *MailSendRequest) { *r = MailSendRequest{} }, []string{CodeInvalidRecipients, CodeUnknownMode, CodeProposalMissing, CodeRecipientMissing}},
	} {
		for _, lang := range []string{"en", "fr"} {
			req := good
			c.change(&req)
			checkRefusals(t, lang+", "+c.name, EvaluateMailSend(req, mustTranslator(t, lang)), c.want...)
		}
	}
	sent := good
	sent.Proposal.State = ProposalStateSent
	got := EvaluateMailSend(sent, mustTranslator(t, "en"))
	if !hasString(refusalCodes(got), CodeProposalNotValidated) {
		t.Errorf("a proposal already sent goes again: %+v", got)
	}
}

func TestProposalMailRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	original := &OriginalMail{ID: 7, AuthorMail: "ida@example.com", Subject: "Budget"}
	good := MailAgainstProposal{
		Proposal: DecidedProposal{ID: 3, MessageID: ptr(int64(7)), ChannelType: ChannelMail, Text: "See you"},
		Mail:     MailContent{Operation: MailReply, Subject: "Re: Budget", Recipients: oneRecipient},
		Text:     " See you\r\n", Original: original, Owner: []string{"me@example.com"},
	}
	file := []MailFile{{Name: "a", Size: 1, Seal: strings.Repeat("a", 64)}}
	for _, c := range []struct {
		name   string
		change func(*MailAgainstProposal)
		want   []string
	}{
		{"the one they decided", func(*MailAgainstProposal) {}, nil},
		{"more, with an approval", func(c *MailAgainstProposal) {
			c.Mail.Recipients, c.Mail.Subject, c.Mail.Files, c.ExtraApproval = allRoles, "Other", file, true
		}, nil},
		{"proposal of a chat", func(c *MailAgainstProposal) { c.Proposal.ChannelType = ChannelTypeChat1a1 }, []string{CodeProposalNotAnEmail}},
		{"proposal of no channel", func(c *MailAgainstProposal) { c.Proposal.ChannelType = "" }, []string{CodeProposalNotAnEmail}},
		{"proposal that answers nothing", func(c *MailAgainstProposal) { c.Proposal.MessageID = nil }, []string{CodeProposalNotAnEmail}},
		{"proposal for another mail", func(c *MailAgainstProposal) { c.Proposal.MessageID = ptr(int64(8)) }, []string{CodeProposalForOtherMessage}},
		{"another mail, with an approval", func(c *MailAgainstProposal) { c.Proposal.MessageID, c.ExtraApproval = ptr(int64(8)), true }, []string{CodeProposalForOtherMessage}},
		{"another text", func(c *MailAgainstProposal) { c.Text = "See you soon" }, []string{CodeProposalEmailDifferent}},
		{"another text, with an approval", func(c *MailAgainstProposal) { c.Text, c.ExtraApproval = "See you soon", true }, []string{CodeProposalEmailDifferent}},
		{"more recipients", func(c *MailAgainstProposal) { c.Mail.Recipients = allRoles }, []string{CodeProposalEmailDifferent}},
		{"another subject", func(c *MailAgainstProposal) { c.Mail.Subject = "Budget" }, []string{CodeProposalEmailDifferent}},
		{"a file", func(c *MailAgainstProposal) { c.Mail.Files = file }, []string{CodeProposalEmailDifferent}},
		{"forward", func(c *MailAgainstProposal) { c.Mail.Operation = MailForward }, []string{CodeProposalEmailDifferent}},
		{"forward, with an approval", func(c *MailAgainstProposal) { c.Mail.Operation, c.ExtraApproval = MailForward, true }, []string{CodeProposalEmailDifferent}},
		{"new mail", func(c *MailAgainstProposal) { c.Mail.Operation, c.Original, c.ExtraApproval = MailCreate, nil, true }, []string{CodeProposalEmailDifferent}},
		{"nothing filled in", func(c *MailAgainstProposal) { *c = MailAgainstProposal{} }, []string{CodeProposalNotAnEmail}},
	} {
		check := good
		c.change(&check)
		checkRefusals(t, c.name, ProposalMailRefusals(check, tr), c.want...)
	}
}

func TestMailApprovalRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name     string
		approval MailApproval
		want     []string
	}{
		{"in the thread", MailApproval{Source: "bridge", Thread: ptr(int64(4)), OwnerThread: ptr(int64(4))}, nil},
		{"in the notes", MailApproval{Source: approvalSourceNotes}, nil},
		{"declared", MailApproval{Source: ApprovalSourceDeclared}, nil},
		{"in another thread", MailApproval{Source: "bridge", Thread: ptr(int64(5)), OwnerThread: ptr(int64(4))}, []string{CodeApprovalOutsideThread}},
		{"thread not known", MailApproval{Source: "bridge", OwnerThread: ptr(int64(4))}, []string{CodeApprovalOutsideThread}},
		{"thread of the owner not known", MailApproval{Source: "bridge", Thread: ptr(int64(4))}, []string{CodeApprovalOutsideThread}},
		{"nothing filled in", MailApproval{}, []string{CodeApprovalOutsideThread}},
		{"already used", MailApproval{Source: ApprovalSourceDeclared, AlreadyUsed: true}, []string{CodeApprovalAlreadyUsed}},
		{"both", MailApproval{AlreadyUsed: true}, []string{CodeApprovalOutsideThread, CodeApprovalAlreadyUsed}},
	} {
		checkRefusals(t, c.name, MailApprovalRefusals(c.approval, tr), c.want...)
	}
}

func TestFinalMailSubject(t *testing.T) {
	for _, c := range []struct{ operation, given, original, want string }{
		{MailReply, "", "Good evening", "Re: Good evening"},
		{MailReply, "", "RE : Good evening", "RE : Good evening"},
		{MailReply, "", "r\u00e9f: x", "r\u00e9f: x"},
		{MailReply, "", "re\u00a0: x", "re\u00a0: x"},
		{MailReply, "", "Rex", "Re: Rex"},
		{MailReply, " S ", "x", "S"},
		{MailForward, "", "fwd: x", "fwd: x"},
		{MailForward, "", "x", "TR: x"},
		{MailForward, "", "Re: x", "TR: Re: x"},
		{MailCreate, "", "x", ""},
		{"", "", "x", ""},
	} {
		if got := FinalMailSubject(c.operation, c.given, c.original); got != c.want {
			t.Errorf("FinalMailSubject(%q, %q, %q) = %q, want %q", c.operation, c.given, c.original, got, c.want)
		}
	}
}
