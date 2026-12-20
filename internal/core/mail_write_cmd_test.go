// Pure negative and positive unit tests for `EvaluateMailWrite` and supporting mail-write helpers.

package core

import (
	"slices"
	"strings"
	"testing"
)

func mailWriteValidReq() MailWriteGateRequest {
	return MailWriteGateRequest{
		Operation: MailCreate,
		Recipients: MailRecipients{
			To: []string{"camille@client.example"},
		},
		Provider: "imap",
		Mode: SendMode{
			Send: SendProposal,
			Mark: MarkNinja,
		},
		VerifyMode: "none",
		Approval: ApprovalEvidence{
			Present:     true,
			CheckStatus: ApprovalStatusUnverified,
			Source:      ApprovalSourceDeclared,
		},
		ApprovalGiven: true,
		MailApproval: &MailApproval{
			Source: ApprovalSourceDeclared,
		},
		Subject:            "Status",
		Text:               "Hello Camille.",
		BlindCopySupported: true,
		CheckPreflight:     true,
		Preflight: &SealedPreflight{
			ID:         7,
			State:      PreflightStateConfirmed,
			ExpiresAt:  "2030-01-01T00:20:00Z",
			Action:     PreflightActionMail,
			ChannelID:  10,
			Commitment: CommitmentNo,
			TextSeal:   SealText("Hello Camille."),
		},
		PreflightUse: PreflightUse{
			Action:        PreflightActionMail,
			ChannelID:     10,
			TextSeal:      SealText("Hello Camille."),
			MailOperation: MailCreate,
			Now:           "2030-01-01T00:00:00Z",
		},
		ConfirmedMail: &ConfirmedMail{
			MailContent: MailContent{
				Operation:  MailCreate,
				Subject:    "Status",
				Recipients: MailRecipients{To: []string{"camille@client.example"}},
				Files:      []MailFile{},
			},
			Seal: SealMail(MailContent{
				Operation:  MailCreate,
				Subject:    "Status",
				Recipients: MailRecipients{To: []string{"camille@client.example"}},
				Files:      []MailFile{},
			}),
		},
	}
}

func TestEvaluateMailWriteGuards(t *testing.T) {
	tr := mustTranslator(t, "en")
	good := mailWriteValidReq()
	if got := EvaluateMailWrite(good, tr); len(got) != 0 {
		t.Fatalf("valid request refused: %+v", got)
	}

	asIs := AnswerValidatedAsIs
	origID := int64(42)
	for _, tc := range []struct {
		name   string
		mutate func(*MailWriteGateRequest)
		want   []string
	}{
		{
			name:   "missing channel",
			mutate: func(r *MailWriteGateRequest) { r.ChannelMissing = true; r.CheckPreflight = false },
			want:   []string{CodeMailChannelMissing},
		},
		{
			name: "missing approval and proposal",
			mutate: func(r *MailWriteGateRequest) {
				r.Approval, r.ApprovalGiven, r.MailApproval = ApprovalEvidence{}, false, nil
			},
			want: []string{CodeProposalMissing},
		},
		{
			name: "unverified approval in notes mode",
			mutate: func(r *MailWriteGateRequest) {
				r.VerifyMode = ApprovalVerifyNotes
				r.PreflightUse.Agreement = CheckMailApproval(r.Approval, ApprovalVerifyNotes)
			},
			want: []string{CodeApprovalUnverified},
		},
		{
			name: "approval already used",
			mutate: func(r *MailWriteGateRequest) {
				r.MailApproval = &MailApproval{Source: ApprovalSourceDeclared, AlreadyUsed: true}
			},
			want: []string{CodeApprovalAlreadyUsed},
		},
		{
			name: "approval outside thread",
			mutate: func(r *MailWriteGateRequest) {
				r.MailApproval = &MailApproval{Source: ApprovalSourceBridge, Thread: ptr(int64(9)), OwnerThread: ptr(int64(4))}
			},
			want: []string{CodeApprovalOutsideThread},
		},
		{
			name:   "missing preflight",
			mutate: func(r *MailWriteGateRequest) { r.Preflight = nil },
			want:   []string{CodePreflightMissing},
		},
		{
			name: "consumed preflight",
			mutate: func(r *MailWriteGateRequest) {
				r.Preflight.State = PreflightStateConsumed
				r.Preflight.SendID = ptr(int64(11))
			},
			want: []string{CodePreflightAlreadyUsed},
		},
		{
			name:   "expired preflight",
			mutate: func(r *MailWriteGateRequest) { r.Preflight.ExpiresAt = "2029-12-31T23:59:00Z" },
			want:   []string{CodePreflightExpired},
		},
		{
			name: "commitment barrier without mandate or agreement",
			mutate: func(r *MailWriteGateRequest) {
				r.Preflight.Commitment = CommitmentYes
				r.PreflightUse.CommitmentMandate = false
				r.PreflightUse.Agreement = CheckMailApproval(ApprovalEvidence{}, ApprovalVerifyNotes)
			},
			want: []string{CodeCommitmentWithoutMandate},
		},
		{
			name:   "mode never",
			mutate: func(r *MailWriteGateRequest) { r.Mode.Send = SendNever },
			want:   []string{CodeModeNever},
		},
		{
			name: "manual assistant tag",
			mutate: func(r *MailWriteGateRequest) {
				r.Text = DefaultMarkText + " Hello"
				r.PreflightUse.TextSeal = SealText(r.Text)
				r.Preflight.TextSeal = r.PreflightUse.TextSeal
			},
			want: []string{CodeManualMark},
		},
		{
			name: "unread attachments on forward",
			mutate: func(r *MailWriteGateRequest) {
				r.Operation = MailForward
				r.UnreadAttachments = 2
				r.ConfirmedMail.Operation = MailForward
				r.ConfirmedMail.Seal = SealMail(r.ConfirmedMail.MailContent)
			},
			want: []string{CodeAttachmentsUnread},
		},
		{
			name:   "connector draft only",
			mutate: func(r *MailWriteGateRequest) { r.ConnectorDraftOnlyMsg = "draft mode active" },
			want:   []string{CodeDraftMode},
		},
		{
			name:   "uncertain mail pending",
			mutate: func(r *MailWriteGateRequest) { r.UncertainSendID = ptr(int64(88)) },
			want:   []string{CodeMailUncertain},
		},
		{
			name: "proposal text mismatch",
			mutate: func(r *MailWriteGateRequest) {
				r.Operation = MailReply
				r.Original = &OriginalMail{ID: origID, AuthorMail: "camille@client.example", Subject: "Hi"}
				r.Subject = "Re: Hi"
				r.ConfirmedMail.Operation = MailReply
				r.ConfirmedMail.Subject = "Re: Hi"
				r.ConfirmedMail.Seal = SealMail(r.ConfirmedMail.MailContent)
				r.Proposal = &ProposalDecision{Present: true, State: ProposalStateDecided, Answer: &asIs}
				r.DecidedProposal = &DecidedProposal{ID: 5, MessageID: &origID, ChannelType: ChannelMail, Text: "Different text."}
			},
			want: []string{CodeProposalEmailDifferent},
		},
		{
			name:   "binding subject mismatch",
			mutate: func(r *MailWriteGateRequest) { r.Subject = "Changed Subject" },
			want:   []string{CodePreflightSubjectDifferent},
		},
		{
			name:   "inline images unsupported",
			mutate: func(r *MailWriteGateRequest) { r.HasInlineImages = true; r.InlineImagesSupported = false },
			want:   []string{CodeInlineImageRefused},
		},
		{
			name:   "unreadable source attachments on real forward",
			mutate: func(r *MailWriteGateRequest) { r.SourceAttachmentsError = "stale uid" },
			want:   []string{CodeUnreadableSourceAttachments},
		},
	} {
		req := mailWriteValidReq()
		// clone pointer fields mutated by tests
		pf := *req.Preflight
		req.Preflight = &pf
		cm := *req.ConfirmedMail
		req.ConfirmedMail = &cm
		tc.mutate(&req)

		got := EvaluateMailWrite(req, tr)
		var codes []string
		for _, r := range got {
			codes = append(codes, PublicCode(r.Code))
		}
		if !slices.Equal(codes, tc.want) {
			t.Errorf("%s: got codes %v, want %v (full: %+v)", tc.name, codes, tc.want, got)
		}
	}
}

func TestMailWriteCmdHelpers(t *testing.T) {
	tr := mustTranslator(t, "en")
	if got := MailUnreadAttachments(false, nil); got != 0 {
		t.Errorf("no attachments = %d, want 0", got)
	}
	if got := MailUnreadAttachments(true, nil); got != 1 {
		t.Errorf("flag without rows = %d, want 1", got)
	}
	now := "2026-01-01T00:00:00Z"
	if got := MailUnreadAttachments(true, []*string{&now, nil}); got != 1 {
		t.Errorf("mixed read times = %d, want 1", got)
	}
	row1 := ApprovalRow{Source: ApprovalSourceNotes, ExternalRef: strPtr("fx-1")}
	row2 := ApprovalRow{Source: ApprovalSourceNotes, ExternalRef: strPtr("fx-1")}
	if got := TraceApprovals([]*ApprovalRow{&row1, &row2}, tr); got != "notes fx-1" {
		t.Errorf("TraceApprovals = %q, want %q", got, "notes fx-1")
	}
	if got := TraceApprovals(nil, tr); got != "-" {
		t.Errorf("TraceApprovals(nil) = %q, want -", got)
	}
	parsed, ok := ParseMailFilesJSON(`[{"nom":"a.txt","taille":5,"sha256":"` + strings.Repeat("a", 64) + `","mime":"text/plain"}]`)
	if !ok || len(parsed) != 1 || parsed[0].Name != "a.txt" || parsed[0].Size != 5 {
		t.Errorf("ParseMailFilesJSON failed: ok=%v, parsed=%+v", ok, parsed)
	}
}
