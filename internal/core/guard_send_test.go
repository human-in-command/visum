package core

import (
	"reflect"
	"strings"
	"testing"
)

// refusalCodes lists the codes of some refusals, in order.
func refusalCodes(refusals []Refusal) []string {
	codes := []string{}
	for _, r := range refusals {
		codes = append(codes, r.Code)
	}
	return codes
}

const guardNow = "2026-10-16T09:00:00Z"

// verified and declared are the two approvals that may count.
var (
	verifiedApproval = ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusVerified}
	declaredApproval = ApprovalEvidence{Present: true, Source: ApprovalSourceDeclared}
)

// standingMandate is an active mandate backed by a verified approval.
func standingMandate(change func(*MandateEvidence)) *MandateEvidence {
	m := &MandateEvidence{State: MandateStateActive, ApprovalID: ptr(int64(4)), ApprovalStatus: ApprovalStatusVerified}
	if change != nil {
		change(m)
	}
	return m
}

// allowedSend is a send every guardrail lets go: a decided proposal, in a chat whose two members were read again.
func allowedSend(change func(*SendRequest)) SendRequest {
	req := SendRequest{Mode: SendMode{Send: SendProposal}, TargetKind: TargetChat, Now: guardNow, Text: "See you soon",
		Proposal: ProposalDecision{Present: true, State: ProposalStateDecided}, Approval: verifiedApproval,
		Members: MemberEvidence{Reread: true, Seen: []string{"a@example.com", "b@example.com"}}}
	if change != nil {
		change(&req)
	}
	return req
}

// automaticSend is the same on the automatic way.
func automaticSend(change func(*SendRequest)) SendRequest {
	return allowedSend(func(req *SendRequest) {
		req.Mode.Send, req.Proposal, req.Approval, req.Mandate = SendAuto, ProposalDecision{}, ApprovalEvidence{}, standingMandate(nil)
		if change != nil {
			change(req)
		}
	})
}

// TestGuardCodesAreGuardrails checks that each code of this package is in the catalogue, under its public name, in the
// family that exits 3.
func TestGuardCodesAreGuardrails(t *testing.T) {
	for _, code := range []string{
		CodeAutoSuspended, CodeAutoSendCapReached, CodeAutoAttachmentBlocked, CodeModeNever, CodeUnknownMode, CodeProposalMissing, CodeProposalNotValidated, CodeApprovalMissing,
		CodeApprovalUnverified, CodeInactiveMandate, CodeMandateWithoutApproval, CodeMandateApprovalUnverified,
		CodeMailWithoutOwner, CodeUnconfirmedMembers, CodeUnexpectedMember, CodeForbiddenTerm, CodeAttachmentsUnread,
		CodeUnsupportedChannel, CodeContentBlocked, CodeQualificationRequired, CodePersonSealed,
	} {
		entry, known := Lookup(code)
		if !known || entry.Public != code {
			t.Errorf("%q is no public code of the catalogue", code)
		}
		if exit := ExitCode(code); exit != 3 {
			t.Errorf("%q exits %d, want 3", code, exit)
		}
	}
}

func TestEvaluateSend(t *testing.T) {
	revoked := func(state string) *MandateEvidence {
		return standingMandate(func(m *MandateEvidence) { m.State = state })
	}
	for _, c := range []struct {
		name string
		req  SendRequest
		want []string
	}{
		// What goes.
		{"decided proposal", allowedSend(nil), []string{}},
		{"validated proposal", allowedSend(func(r *SendRequest) { r.Proposal.State = ProposalStateValidated }), []string{}},
		{"corrected answer", allowedSend(func(r *SendRequest) { r.Proposal.Answer = ptr("corrige") }), []string{}},
		{"declared approval, verification off", allowedSend(func(r *SendRequest) { r.Approval, r.VerifyMode = declaredApproval, "none" }), []string{}},
		{"mandate", automaticSend(nil), []string{}},
		{"mandate not ended yet", automaticSend(func(r *SendRequest) { r.Mandate.ExpiresAt = "2026-10-16T09:00:01Z" }), []string{}},
		{"mandate and decided proposal", automaticSend(func(r *SendRequest) { r.Proposal = ProposalDecision{Present: true, State: ProposalStateDecided} }), []string{}},
		{"kill switch, proposal way", allowedSend(func(r *SendRequest) { r.AutoSuspended = true }), []string{}},
		{"kill switch, validated by the owner", allowedSend(func(r *SendRequest) { r.AutoSuspended, r.Mode.Send = true, SendAuto }), []string{}},
		{"mail to the owner", allowedSend(func(r *SendRequest) { r.TargetKind, r.MailToOwner = TargetMail, true }), []string{}},

		// The mode.
		{"never", allowedSend(func(r *SendRequest) { r.Mode.Send = SendNever }), []string{CodeModeNever}},
		{"never, kill switch and mandate", automaticSend(func(r *SendRequest) { r.AutoSuspended, r.Mode.Send = true, SendNever }), []string{CodeModeNever}},
		{"unknown mode", allowedSend(func(r *SendRequest) { r.Mode.Send = "whatever" }), []string{CodeUnknownMode}},
		{"empty mode", allowedSend(func(r *SendRequest) { r.Mode.Send = "" }), []string{CodeUnknownMode}},
		{"mode in another case", automaticSend(func(r *SendRequest) { r.Mode.Send = "AUTO" }), []string{CodeUnknownMode}},

		// The proposal and its approval.
		{"no proposal", allowedSend(func(r *SendRequest) { r.Proposal = ProposalDecision{} }), []string{CodeProposalMissing}},
		{"open proposal", allowedSend(func(r *SendRequest) { r.Proposal.State = ProposalStateOpen }), []string{CodeProposalNotValidated}},
		{"sent proposal", allowedSend(func(r *SendRequest) { r.Proposal.State = ProposalStateSent }), []string{CodeProposalNotValidated}},
		{"dropped proposal", allowedSend(func(r *SendRequest) { r.Proposal.State = ProposalStateDropped }), []string{CodeProposalNotValidated}},
		{"proposal of no state", allowedSend(func(r *SendRequest) { r.Proposal.State = "" }), []string{CodeProposalNotValidated}},
		{"refused by the owner", allowedSend(func(r *SendRequest) { r.Proposal.Answer = ptr("refuse") }), []string{CodeProposalNotValidated}},
		{"left without follow-up", allowedSend(func(r *SendRequest) { r.Proposal.Answer = ptr("sans_suite") }), []string{CodeProposalNotValidated}},
		{"no approval", allowedSend(func(r *SendRequest) { r.Approval = ApprovalEvidence{} }), []string{CodeApprovalUnverified}},
		{"approval not found", allowedSend(func(r *SendRequest) { r.Approval.CheckStatus = ApprovalStatusNotFound }), []string{CodeApprovalUnverified}},
		{"approval of someone else", allowedSend(func(r *SendRequest) { r.Approval.CheckStatus = ApprovalStatusWrongAuthor }), []string{CodeApprovalUnverified}},
		{"approval of no status", allowedSend(func(r *SendRequest) { r.Approval.CheckStatus = "" }), []string{CodeApprovalUnverified}},
		{"declared approval, no verification given", allowedSend(func(r *SendRequest) { r.Approval = declaredApproval }), []string{CodeApprovalUnverified}},
		{"declared approval, notes", allowedSend(func(r *SendRequest) { r.Approval, r.VerifyMode = declaredApproval, "notes" }), []string{CodeApprovalUnverified}},
		{"declared approval, bridge", allowedSend(func(r *SendRequest) { r.Approval, r.VerifyMode = declaredApproval, "bridge" }), []string{CodeApprovalUnverified}},
		{"wrong author, verification off", allowedSend(func(r *SendRequest) {
			r.Approval, r.VerifyMode = ApprovalEvidence{Present: true, CheckStatus: ApprovalStatusWrongAuthor}, "none"
		}), []string{CodeApprovalUnverified}},

		// The mandate.
		{"no mandate", automaticSend(func(r *SendRequest) { r.Mandate = nil }), []string{CodeInactiveMandate, CodeMandateWithoutApproval}},
		{"revoked", automaticSend(func(r *SendRequest) { r.Mandate = revoked("revoque") }), []string{CodeInactiveMandate}},
		{"proposed", automaticSend(func(r *SendRequest) { r.Mandate = revoked("propose") }), []string{CodeInactiveMandate}},
		{"expired state", automaticSend(func(r *SendRequest) { r.Mandate = revoked(MandateStateExpired) }), []string{CodeInactiveMandate}},
		{"no state", automaticSend(func(r *SendRequest) { r.Mandate = revoked("") }), []string{CodeInactiveMandate}},
		{"ended", automaticSend(func(r *SendRequest) { r.Mandate.ExpiresAt = "2026-10-01T00:00:00Z" }), []string{CodeInactiveMandate}},
		{"ends now", automaticSend(func(r *SendRequest) { r.Mandate.ExpiresAt = guardNow }), []string{CodeInactiveMandate}},
		{"ended, written with an offset", automaticSend(func(r *SendRequest) { r.Mandate.ExpiresAt = "2026-10-16T10:30:00+02:00" }), []string{CodeInactiveMandate}},
		{"end that does not read", automaticSend(func(r *SendRequest) { r.Mandate.ExpiresAt = "sometime" }), []string{CodeInactiveMandate}},
		{"end without a current instant", automaticSend(func(r *SendRequest) { r.Mandate.ExpiresAt, r.Now = "2026-12-16T00:00:00Z", "" }), []string{CodeInactiveMandate}},
		{"no approval behind it", automaticSend(func(r *SendRequest) { r.Mandate.ApprovalID = nil }), []string{CodeMandateWithoutApproval}},
		{"approval zero behind it", automaticSend(func(r *SendRequest) { r.Mandate.ApprovalID = ptr(int64(0)) }), []string{CodeMandateWithoutApproval}},
		{"approval not verified", automaticSend(func(r *SendRequest) { r.Mandate.ApprovalStatus = "" }), []string{CodeMandateApprovalUnverified}},
		{"approval of someone else behind it", automaticSend(func(r *SendRequest) { r.Mandate.ApprovalStatus = ApprovalStatusWrongAuthor }), []string{CodeMandateApprovalUnverified}},
		{"declared approval behind it, bridge", automaticSend(func(r *SendRequest) {
			r.Mandate.ApprovalStatus, r.Mandate.ApprovalSource, r.VerifyMode = "", ApprovalSourceDeclared, "bridge"
		}), []string{CodeMandateApprovalUnverified}},
		{"declared approval behind it, verification off", automaticSend(func(r *SendRequest) {
			r.Mandate.ApprovalStatus, r.Mandate.ApprovalSource, r.VerifyMode = "", ApprovalSourceDeclared, "none"
		}), []string{}},

		// The automatic way never jumps over a question put to the owner.
		{"mandate over an open proposal", automaticSend(func(r *SendRequest) { r.Proposal = ProposalDecision{Present: true, State: ProposalStateOpen} }), []string{CodeProposalNotValidated}},
		{"mandate over a dropped proposal", automaticSend(func(r *SendRequest) { r.Proposal = ProposalDecision{Present: true, State: ProposalStateDropped} }), []string{CodeProposalNotValidated}},
		{"never over an open proposal", allowedSend(func(r *SendRequest) { r.Mode.Send, r.Proposal.State = SendNever, ProposalStateOpen }), []string{CodeModeNever, CodeProposalNotValidated}},

		// The kill switch.
		{"kill switch", automaticSend(func(r *SendRequest) { r.AutoSuspended = true }), []string{CodeAutoSuspended}},
		{"kill switch, open proposal", automaticSend(func(r *SendRequest) {
			r.AutoSuspended, r.Proposal, r.Approval = true, ProposalDecision{Present: true, State: ProposalStateOpen}, verifiedApproval
		}), []string{CodeAutoSuspended, CodeProposalNotValidated}},
		{"kill switch, approval not verified", automaticSend(func(r *SendRequest) {
			r.AutoSuspended, r.Proposal, r.Approval = true, ProposalDecision{Present: true, State: ProposalStateDecided}, declaredApproval
		}), []string{CodeAutoSuspended}},
		{"kill switch, no mandate", automaticSend(func(r *SendRequest) { r.AutoSuspended, r.Mandate = true, nil }), []string{CodeAutoSuspended, CodeInactiveMandate, CodeMandateWithoutApproval}},

		// The target, the terms, the attachments.
		{"mail to someone else", allowedSend(func(r *SendRequest) { r.TargetKind = TargetMail }), []string{CodeMailWithoutOwner}},
		{"unknown target", allowedSend(func(r *SendRequest) { r.TargetKind = "agenda" }), []string{CodeUnsupportedChannel}},
		{"no target", allowedSend(func(r *SendRequest) { r.TargetKind = "" }), []string{CodeUnsupportedChannel}},
		{"forbidden term", allowedSend(func(r *SendRequest) { r.ForbiddenTerms, r.Text = []string{"Bridge"}, "via BRIDGE." }), []string{CodeForbiddenTerm}},
		{"unread attachment", allowedSend(func(r *SendRequest) { r.UnreadAttachments = 1 }), []string{CodeAttachmentsUnread}},

		// Every refusal is told, in order.
		{"everything at once", allowedSend(func(r *SendRequest) {
			r.Proposal.State, r.Approval, r.TargetKind = ProposalStateOpen, ApprovalEvidence{}, TargetMail
			r.ForbiddenTerms, r.Text, r.UnreadAttachments = []string{"Bridge"}, "via bridge", 2
		}), []string{CodeProposalNotValidated, CodeApprovalUnverified, CodeMailWithoutOwner, CodeForbiddenTerm, CodeAttachmentsUnread}},
		{"nothing filled in", SendRequest{}, []string{CodeUnknownMode, CodeUnsupportedChannel}},
	} {
		refusals := EvaluateSend(c.req, mustTranslator(t, "en"))
		if got := refusalCodes(refusals); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: refusals %q, want %q", c.name, got, c.want)
		}
		for _, r := range refusals {
			if r.Reason == "" || r.Rule == "" || strings.HasPrefix(r.Reason, "regles.") || strings.HasPrefix(r.Rule, "regles.") {
				t.Errorf("%s: refusal without a reason or a rule: %+v", c.name, r)
			}
		}
	}
}

// TestMemberRefusals covers who reads a message, on every kind of target.
func TestMemberRefusals(t *testing.T) {
	a, b, stranger := "a@example.com", "b@example.com", "stranger@example.com"
	for _, c := range []struct {
		name   string
		target string
		ev     MemberEvidence
		want   []string
	}{
		{"group as expected, case aside", TargetGroup, MemberEvidence{Reread: true, Expected: []string{a, "B@example.com"}, Seen: []string{"A@Example.com ", b}}, []string{}},
		{"group with someone missing", TargetGroup, MemberEvidence{Reread: true, Expected: []string{a, b}, Seen: []string{a}}, []string{}},
		{"group with a stranger", TargetGroup, MemberEvidence{Reread: true, Expected: []string{a}, Seen: []string{a, stranger}}, []string{CodeUnexpectedMember}},
		{"group with nobody expected", TargetGroup, MemberEvidence{Reread: true, Seen: []string{a}}, []string{CodeUnexpectedMember}},
		{"group not read again", TargetGroup, MemberEvidence{Expected: []string{a}, Seen: []string{a}}, []string{CodeUnexpectedMember}},
		{"group, look-alike address", TargetGroup, MemberEvidence{Reread: true, Expected: []string{"ida@example.com"}, Seen: []string{"İda@example.com"}}, []string{CodeUnexpectedMember}},
		{"group confirmed", TargetGroup, MemberEvidence{Reread: true, ConfirmedAtPreflight: true, ExpectedKnown: true, Expected: []string{a, b}, Seen: []string{a, b}}, []string{}},
		{"group never confirmed", TargetGroup, MemberEvidence{Reread: true, ConfirmedAtPreflight: true, Seen: []string{a}}, []string{CodeUnconfirmedMembers}},
		{"group never confirmed nor read again", TargetGroup, MemberEvidence{ConfirmedAtPreflight: true}, []string{CodeUnconfirmedMembers}},
		{"group confirmed, then joined", TargetGroup, MemberEvidence{Reread: true, ConfirmedAtPreflight: true, ExpectedKnown: true, Expected: []string{a}, Seen: []string{a, stranger}}, []string{CodeUnexpectedMember}},
		{"group confirmed as empty", TargetGroup, MemberEvidence{Reread: true, ConfirmedAtPreflight: true, ExpectedKnown: true, Seen: []string{a}}, []string{CodeUnexpectedMember}},
		{"guarded chat, someone missing", TargetGroup, MemberEvidence{OneToOne: true, Reread: true, Expected: []string{a, "B@example.com"}, Seen: []string{a}}, []string{CodeUnexpectedMember}},
		{"guarded chat, not read again", TargetGroup, MemberEvidence{OneToOne: true, Expected: []string{a}}, []string{CodeUnexpectedMember}},
		{"chat of two", TargetChat, MemberEvidence{OneToOne: true, Reread: true, Seen: []string{a, b}}, []string{}},
		{"chat of three", TargetChat, MemberEvidence{OneToOne: true, Reread: true, Seen: []string{a, b, stranger}}, []string{CodeUnexpectedMember}},
		{"chat without the contact", TargetChat, MemberEvidence{OneToOne: true, Reread: true, Seen: []string{a}, Expected: []string{b}}, []string{CodeUnexpectedMember}},
		{"chat of three without the contact", TargetChat, MemberEvidence{OneToOne: true, Reread: true, Seen: []string{a, stranger, "c@example.com"}, Expected: []string{b}}, []string{CodeUnexpectedMember, CodeUnexpectedMember}},
		{"chat not read again", TargetChat, MemberEvidence{OneToOne: true, Seen: []string{a, b}}, []string{CodeUnexpectedMember}},
		{"chat, nothing filled in", TargetChat, MemberEvidence{}, []string{CodeUnexpectedMember}},
		{"chat this send opens", TargetChat, MemberEvidence{NewConversation: true}, []string{}},
		{"mail", TargetMail, MemberEvidence{}, []string{}},
	} {
		refusals := memberRefusals(mustTranslator(t, "en"), c.ev, c.target)
		if got := refusalCodes(refusals); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: refusals %q, want %q", c.name, got, c.want)
		}
	}
}

// TestSendReasons checks what the refusals say: names, counts, the rule that decided.
func TestSendReasons(t *testing.T) {
	tr := mustTranslator(t, "en")
	only := func(name string, req SendRequest) Refusal {
		t.Helper()
		refusals := EvaluateSend(req, tr)
		if len(refusals) != 1 {
			t.Fatalf("%s: %d refusals, want 1: %+v", name, len(refusals), refusals)
		}
		return refusals[0]
	}
	group := only("group", allowedSend(func(r *SendRequest) {
		r.TargetKind = TargetGroup
		r.Members = MemberEvidence{Reread: true, Seen: []string{"z@example.com", "y " + unsafeAddressMark, "z@example.com"}}
	}))
	if !strings.Contains(group.Reason, "y "+unsafeAddressMark+", z@example.com") || !strings.Contains(group.Reason, tr.T("regles.membre_adresse_non_sure")) {
		t.Errorf("unexpected members: %q", group.Reason)
	}
	if group.Rule != "guarded_channel exact_members" {
		t.Errorf("rule = %q", group.Rule)
	}
	if never := only("never", allowedSend(func(r *SendRequest) { r.Mode = SendMode{Send: SendNever, RuleID: ptr(int64(12))} })); never.Rule != "mode_rule 12" {
		t.Errorf("rule of a matrix refusal = %q", never.Rule)
	}
	if never := only("never by default", allowedSend(func(r *SendRequest) { r.Mode.Send = SendNever })); never.Rule != tr.T("regles.matrice_defaut") {
		t.Errorf("rule of a default refusal = %q", never.Rule)
	}
	asked := only("agreement", allowedSend(func(r *SendRequest) { r.Proposal, r.Mode.OnOwnerAgreement = ProposalDecision{}, "ask first" }))
	if asked.Reason != "ask first" {
		t.Errorf("reason of a missing proposal = %q", asked.Reason)
	}
	sent := only("sent", allowedSend(func(r *SendRequest) { r.Proposal.State = ProposalStateSent }))
	refused := only("refused", allowedSend(func(r *SendRequest) { r.Proposal.Answer = ptr("refuse") }))
	if !strings.Contains(sent.Reason, tr.T("regles.proposition_deja_envoyee")) || sent.Reason == refused.Reason {
		t.Errorf("a proposal already sent reads %q", sent.Reason)
	}
	terms := only("terms", allowedSend(func(r *SendRequest) {
		r.ForbiddenTerms, r.Text = []string{"Zorglub", "none", "Bridge"}, "bridge and zorglub"
	}))
	if !strings.Contains(terms.Reason, "Zorglub, Bridge") {
		t.Errorf("forbidden terms: %q", terms.Reason)
	}
}

// allowedReaction is a reaction every guardrail lets go, decided by the owner.
func allowedReaction(change func(*ActionRequest)) ActionRequest {
	req := ActionRequest{Mode: SendMode{Send: SendProposal}, Approval: verifiedApproval, Now: guardNow, TargetKind: TargetChat,
		Members: MemberEvidence{OneToOne: true, Reread: true, Seen: []string{"a@example.com"}}}
	if change != nil {
		change(&req)
	}
	return req
}

// automaticReaction is the same on the automatic way.
func automaticReaction(change func(*ActionRequest)) ActionRequest {
	return allowedReaction(func(req *ActionRequest) {
		req.Mode.Send, req.Approval, req.Mandate = SendAuto, ApprovalEvidence{}, standingMandate(nil)
		if change != nil {
			change(req)
		}
	})
}

// TestEvaluateActions covers who decided a reaction and a calendar write: the two answer alike.
func TestEvaluateActions(t *testing.T) {
	gate := &Refusal{Code: "approval_predates", Reason: "too old", Rule: "parole"}
	for _, c := range []struct {
		name string
		req  ActionRequest
		want []string
	}{
		{"said by the owner", allowedReaction(nil), []string{}},
		{"declared, verification off", allowedReaction(func(r *ActionRequest) { r.Approval, r.VerifyMode = declaredApproval, "none" }), []string{}},
		{"mandate", automaticReaction(nil), []string{}},
		{"kill switch, said by the owner", allowedReaction(func(r *ActionRequest) { r.AutoSuspended, r.Mode.Send = true, SendAuto }), []string{}},
		{"never", allowedReaction(func(r *ActionRequest) { r.Mode.Send = SendNever }), []string{CodeModeNever}},
		{"never, with a mandate", automaticReaction(func(r *ActionRequest) { r.Mode.Send, r.AutoSuspended = SendNever, true }), []string{CodeModeNever}},
		{"unknown mode", allowedReaction(func(r *ActionRequest) { r.Mode.Send = "maybe" }), []string{CodeUnknownMode}},
		{"empty mode", allowedReaction(func(r *ActionRequest) { r.Mode.Send = "" }), []string{CodeUnknownMode}},
		{"nobody said it", allowedReaction(func(r *ActionRequest) { r.Approval = ApprovalEvidence{} }), []string{CodeApprovalMissing}},
		{"not verified", allowedReaction(func(r *ActionRequest) { r.Approval.CheckStatus = ApprovalStatusNotFound }), []string{CodeApprovalUnverified}},
		{"declared, bridge", allowedReaction(func(r *ActionRequest) { r.Approval, r.VerifyMode = declaredApproval, "bridge" }), []string{CodeApprovalUnverified}},
		{"refused at the gate", allowedReaction(func(r *ActionRequest) { r.Approval, r.ApprovalRefusal = ApprovalEvidence{}, gate }), []string{"approval_predates"}},
		{"refused at the gate, with a mandate", automaticReaction(func(r *ActionRequest) { r.ApprovalRefusal = gate }), []string{"approval_predates"}},
		{"refused at the gate, yet verified", allowedReaction(func(r *ActionRequest) { r.ApprovalRefusal = gate }), []string{"approval_predates"}},
		{"no mandate", automaticReaction(func(r *ActionRequest) { r.Mandate = nil }), []string{CodeInactiveMandate, CodeMandateWithoutApproval}},
		{"revoked", automaticReaction(func(r *ActionRequest) { r.Mandate.State = "revoque" }), []string{CodeInactiveMandate}},
		{"ended", automaticReaction(func(r *ActionRequest) { r.Mandate.ExpiresAt = guardNow }), []string{CodeInactiveMandate}},
		{"mandate without approval", automaticReaction(func(r *ActionRequest) { r.Mandate.ApprovalID = nil }), []string{CodeMandateWithoutApproval}},
		{"mandate not verified", automaticReaction(func(r *ActionRequest) { r.Mandate.ApprovalStatus = ApprovalStatusWrongAuthor }), []string{CodeMandateApprovalUnverified}},
		{"kill switch", automaticReaction(func(r *ActionRequest) { r.AutoSuspended = true }), []string{CodeAutoSuspended}},
		{"kill switch, approval not verified", automaticReaction(func(r *ActionRequest) { r.AutoSuspended, r.Approval = true, declaredApproval }), []string{CodeAutoSuspended}},
	} {
		tr := mustTranslator(t, "en")
		if got := refusalCodes(EvaluateReaction(c.req, tr)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("reaction, %s: refusals %q, want %q", c.name, got, c.want)
		}
		calendar := c.req
		calendar.TargetKind, calendar.Members = "", MemberEvidence{}
		if got := refusalCodes(EvaluateCalendarWrite(calendar, tr)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("calendar, %s: refusals %q, want %q", c.name, got, c.want)
		}
	}
}

// TestEvaluateReactionTarget covers where a reaction may be set: a chat, its members known.
func TestEvaluateReactionTarget(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*ActionRequest)
		want   []string
	}{
		{"mail", func(r *ActionRequest) { r.TargetKind = TargetMail }, []string{CodeUnsupportedChannel}},
		{"no target", func(r *ActionRequest) { r.TargetKind = "" }, []string{CodeUnsupportedChannel}},
		{"never, on a mail", func(r *ActionRequest) { r.TargetKind, r.Mode.Send = TargetMail, SendNever }, []string{CodeModeNever, CodeUnsupportedChannel}},
		{"chat of three", func(r *ActionRequest) { r.Members.Seen = []string{"a", "b", "c"} }, []string{CodeUnexpectedMember}},
		{"chat not read again", func(r *ActionRequest) { r.Members.Reread = false }, []string{CodeUnexpectedMember}},
		{"group with a stranger", func(r *ActionRequest) {
			r.TargetKind, r.Members = TargetGroup, MemberEvidence{Reread: true, Seen: []string{"a", "b"}, Expected: []string{"a"}}
		}, []string{CodeUnexpectedMember}},
		{"group never confirmed", func(r *ActionRequest) {
			r.TargetKind, r.Members = TargetGroup, MemberEvidence{Reread: true, ConfirmedAtPreflight: true}
		}, []string{CodeUnconfirmedMembers}},
		{"nothing filled in", func(r *ActionRequest) { *r = ActionRequest{} }, []string{CodeUnknownMode, CodeUnsupportedChannel}},
	} {
		if got := refusalCodes(EvaluateReaction(allowedReaction(c.change), mustTranslator(t, "en"))); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: refusals %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMarkSentence(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		mark string
		text *string
		mail bool
		want string
	}{
		{MarkMarquee, nil, false, DefaultMarkText},
		{MarkMarquee, ptr(""), false, DefaultMarkText},
		{MarkMarquee, ptr("my own text"), false, "my own text"},
		{MarkNinja, ptr("my own text"), false, "NINJA"},
		{"", nil, false, "NINJA"},
		{MarkMarquee, ptr("my own text"), true, "NINJA"},
	} {
		if got := MarkSentence(c.mark, c.text, c.mail, tr); !strings.Contains(got, c.want) {
			t.Errorf("MarkSentence(%q, mail %v) = %q, want %q in it", c.mark, c.mail, got, c.want)
		}
	}
	if marked := MarkSentence(MarkMarquee, nil, false, tr); strings.Contains(marked, "NINJA") {
		t.Errorf("a marked text reads %q", marked)
	}
}
