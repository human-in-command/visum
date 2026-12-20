package core

import (
	"slices"
	"strings"
	"testing"
)

func TestMailBlindCopyRefusal(t *testing.T) {
	tr := mustTranslator(t, "en")
	if got := MailBlindCopyRefusal(nil, false, "demo", tr); len(got) != 0 {
		t.Fatalf("expected no refusal without bcc, got %+v", got)
	}
	if got := MailBlindCopyRefusal([]string{"a@example.com"}, true, "imap", tr); len(got) != 0 {
		t.Fatalf("expected no refusal when supported, got %+v", got)
	}
	refusals := MailBlindCopyRefusal([]string{"a@example.com"}, false, "demo", tr)
	if len(refusals) != 1 || refusals[0].Code != CodeBlindCopy || !refusals[0].RuleFirst || !strings.Contains(refusals[0].Reason, "demo") {
		t.Fatalf("unexpected bcc refusal: %+v", refusals)
	}
}

func TestMailOpenRecipientsIncludesBccAndDedupsPIDs(t *testing.T) {
	p1, p2 := int64(10), int64(20)
	prep := MailOpenPrepared{
		Resolved: ResolvedRecipients{
			MailRecipients: MailRecipients{
				To:  []string{"a@example.com", "unknown@other.test"},
				Cc:  []string{"a-alt@example.com"},
				Bcc: []string{"b@example.com"},
			},
		},
		Details: map[string]MailRecipientDetail{
			"a@example.com":      {Address: "a@example.com", PersonID: &p1, Name: "Alice"},
			"unknown@other.test": {Address: "unknown@other.test", PersonID: nil, Name: "unknown@other.test"},
			"a-alt@example.com":  {Address: "a-alt@example.com", PersonID: &p1, Name: "Alice"},
			"b@example.com":      {Address: "b@example.com", PersonID: &p2, Name: "Bob"},
		},
	}
	pids, lines := MailOpenRecipients(prep)
	if !slices.Equal(pids, []int64{10, 20}) {
		t.Fatalf("expected deduplicated pids [10 20], got %v", pids)
	}
	if len(lines) != 4 || lines[1].Name != "unknown@other.test" || lines[3].Address != "b@example.com" {
		t.Fatalf("unexpected recipient lines: %+v", lines)
	}
}

func TestMailBeyondProposal(t *testing.T) {
	tr := mustTranslator(t, "en")
	orig := &OriginalMail{ID: 48, AuthorMail: "sender@partner.test", FromOwner: false, Subject: "Contract"}
	owner := []string{"me@company.test"}

	if MailBeyondProposal(MailCreate, nil, MailRecipients{To: []string{"a@partner.test"}}, owner, 0, tr) {
		t.Fatalf("create is not beyond proposal")
	}
	if MailBeyondProposal(MailReply, orig, MailRecipients{To: []string{"sender@partner.test"}}, owner, 0, tr) {
		t.Fatalf("reply to sender alone without files should not exceed proposal")
	}
	if !MailBeyondProposal(MailReply, orig, MailRecipients{To: []string{"sender@partner.test"}}, owner, 1, tr) {
		t.Fatalf("reply with attachment must exceed proposal")
	}
	if !MailBeyondProposal(MailReply, orig, MailRecipients{To: []string{"sender@partner.test"}, Cc: []string{"other@partner.test"}}, owner, 0, tr) {
		t.Fatalf("reply with extra cc must exceed proposal")
	}
}

func TestMailOpenRenderValueOrderAndSplit(t *testing.T) {
	tr := mustTranslator(t, "en")
	alert := DomainAlert{Address: "ext@other.test", Role: "to"}
	domainWarn := DomainAlertWarning(alert, tr)
	otherWarn := "Large attachments total."
	prep := MailOpenPrepared{
		Operation: MailForward,
		Resolved: ResolvedRecipients{
			MailRecipients: MailRecipients{To: []string{"ext@other.test"}, Cc: []string{}, Bcc: []string{}},
			Removed:        []string{},
		},
		DomainAlerts: []DomainAlert{alert},
		Files: []InspectedAttachment{
			{Name: "doc.pdf", Size: 100, Seal: "abc", MIME: "application/pdf"},
			{Name: "logo", Size: 50, Seal: "def", MIME: "image/png", ContentID: "logo@visum"},
		},
		OriginalAttachments: []string{"orig.xlsx"},
		Warnings:            []string{otherWarn, domainWarn},
		DefaultSubject:      "TR: Budget",
	}
	rendered := MailOpenRenderValue(prep, tr)
	wantKeys := []string{
		"operation", "AVERTISSEMENTS_DESTINATAIRES", "partiront_a", "jamais_repris", "retires", //nolint:misspell // internal keys shared with Python
		"objet_par_defaut", "pieces_jointes", "images_en_ligne", "pieces_du_mail_d_origine", "autres_avertissements", //nolint:misspell // internal keys shared with Python
	}
	gotFields := rendered.Object.Fields()
	if len(gotFields) != len(wantKeys) {
		t.Fatalf("expected %d keys, got %d", len(wantKeys), len(gotFields))
	}
	for i, k := range wantKeys {
		if gotFields[i].Key != k {
			t.Fatalf("key %d: want %q, got %q", i, k, gotFields[i].Key)
		}
	}
	dw, _ := rendered.Object.Get("AVERTISSEMENTS_DESTINATAIRES")
	ow, _ := rendered.Object.Get("autres_avertissements") //nolint:misspell // internal key shared with Python
	if len(dw.List) != 1 || dw.List[0].Text != domainWarn || len(ow.List) != 1 || ow.List[0].Text != otherWarn {
		t.Fatalf("unexpected warning split: domain=%+v other=%+v", dw, ow)
	}
	att, _ := rendered.Object.Get("pieces_jointes")            //nolint:misspell // internal key shared with Python
	inl, _ := rendered.Object.Get("images_en_ligne")           //nolint:misspell // internal key shared with Python
	orig, _ := rendered.Object.Get("pieces_du_mail_d_origine") //nolint:misspell // internal key shared with Python
	if len(att.List) != 1 || len(inl.List) != 1 || len(orig.List) != 1 || orig.List[0].Text != "orig.xlsx" {
		t.Fatalf("unexpected attachment rendering: att=%+v inl=%+v orig=%+v", att, inl, orig)
	}
	next := MailOpenNextStep("PF-9", MailForward, tr)
	if !strings.Contains(next, "PF-9") || !strings.Contains(next, "forward") {
		t.Fatalf("unexpected next step: %q", next)
	}
}
