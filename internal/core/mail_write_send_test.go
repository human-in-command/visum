//nolint:misspell // the internal keys and stored values are French, byte for byte
package core

import (
	"errors"
	"reflect"
	"testing"
)

func TestMailStatusAfterSend(t *testing.T) {
	tr := mustTranslator(t, "en")
	status, reason := MailStatusAfterSend(7, MailReply, nil, tr)
	if status != "envoye" || reason != "email send #7 (repondre)" {
		t.Errorf("sent: %q %q", status, reason)
	}
	status, reason = MailStatusAfterSend(7, MailReply, []string{"a@example.test"}, tr)
	if status != "a_repondre" || reason != "partial send #7" {
		t.Errorf("partial: %q %q", status, reason)
	}
}

func TestMailJournalLine(t *testing.T) {
	answered := int64(100)
	line, err := SendJournalLine("2026-10-20T09:00:00Z", MailJournalKind(MailForward), MailJournalTarget(&answered),
		"- ; PF-7", "Hello.")
	if err != nil {
		t.Fatal(err)
	}
	if want := "2026-10-20 09:00:00Z\tmail-transfert\tmsg-100\t- ; PF-7\t6 car.\n"; line != want {
		t.Errorf("line %q", line)
	}
	if MailJournalKind(MailReply) != "mail-reponse" || MailJournalKind(MailCreate) != "mail-nouveau" ||
		MailJournalTarget(nil) != "creation" {
		t.Error("journal names")
	}
}

func TestMailWriteFate(t *testing.T) {
	tr := mustTranslator(t, "en")
	if err := MailHTTPFailure("Gmail", 200, tr); err != nil {
		t.Errorf("200: %v", err)
	}
	if err := MailHTTPFailure("Gmail", 400, tr); err == nil || WriteMayHaveLeft(err) {
		t.Errorf("400 is certain: %v", err)
	}
	if err := MailHTTPFailure("Gmail", 503, tr); err == nil || !WriteMayHaveLeft(err) {
		t.Errorf("503 is uncertain: %v", err)
	}
	var failure *ConnectorError
	if !errors.As(UncertainMailFailure(3, errors.New("boom"), tr), &failure) || failure.Code != CodeWriteUncertain {
		t.Errorf("uncertain failure: %v", failure)
	}
}

func TestMailAnswers(t *testing.T) {
	tr := mustTranslator(t, "en")
	summary := func() Value { return ObjectValue(NewOrderedObject(Field{Key: "simule", Value: BoolValue(false)})) }
	verified := MailContent{Subject: "Hi", Files: []MailFile{{Name: "a.txt", Size: 1}, {Name: "i.png", ContentID: "c"}}}
	answered := int64(100)
	sent := MailSentValue(summary(), MailDone{SendID: 3, Approval: "- ; PF-7", MessageID: &answered,
		MessageStatus: "a_repondre", Verified: verified, Refused: []string{"a@example.test"}, Commitment: true,
		ClosedIDs: []int64{99}}, tr).Object
	want := []string{"simule", "destinataires_refuses", "envoye", "envoi_id", "http", "parole", "message_statut",
		"journal", "verification_brouillon", "a_noter", "messages_clos_rafale"}
	if got := sent.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	check, _ := sent.Get("verification_brouillon")
	files, _ := check.Object.Get("pieces")
	if len(files.List) != 1 {
		t.Errorf("images of the body are not attachments: %d", len(files.List))
	}
	created := MailSentValue(summary(), MailDone{SendID: 4}, tr).Object
	if v, _ := created.Get("message_statut"); v.Kind != ValueNull {
		t.Errorf("a new mail answers none: %v", v.Kind)
	}
	draft := MailDraftValue(summary(), "Drafts:x", "- ; PF-7", verified, tr).Object
	want = []string{"simule", "envoye", "brouillon_id", "parole", "verification_brouillon", "suite"}
	if got := draft.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("draft keys %v, want %v", got, want)
	}
}

func TestMailMismatch(t *testing.T) {
	tr := mustTranslator(t, "en")
	base := &ConnectorError{Code: CodeExternal, Reason: "differs", Gaps: []string{"a.txt missing"}}
	declared := MailRecipients{To: []string{"a@example.test"}}
	reread := MailRecipients{To: []string{"b@example.test"}}
	err := RecipientsMismatch(base, declared, reread)
	var mismatch *MailMismatch
	var failure *ConnectorError
	if !errors.As(err, &mismatch) || !errors.As(err, &failure) || WriteMayHaveLeft(err) {
		t.Fatalf("a certain connector failure: %v", err)
	}
	refusal := mismatch.Refusal(tr)
	keys := func(r Refusal) []string {
		out := []string{}
		for _, d := range r.Details {
			out = append(out, d.Key)
		}
		return out
	}
	if refusal.Code != "destinataires_ecart" || !reflect.DeepEqual(keys(refusal),
		[]string{"declares", "brouillon_relu", "ecarts", "brouillon_supprime"}) {
		t.Errorf("recipients: %s %v", refusal.Code, keys(refusal))
	}
	if last := refusal.Details[3].Value; last.Kind != ValueNull {
		t.Errorf("no draft, no deletion: %v", last.Kind)
	}
	base.Leftover = ConnectorLeftover{DraftRef: "d1", DraftDeleted: true}
	if !errors.As(AttachmentsMismatch(base), &mismatch) {
		t.Fatal("attachments")
	}
	refusal = mismatch.Refusal(tr)
	if refusal.Code != "pieces_ecart" || !reflect.DeepEqual(keys(refusal), []string{"ecarts", "brouillon_supprime"}) {
		t.Errorf("attachments: %s %v", refusal.Code, keys(refusal))
	}
}

func TestForbiddenRecipients(t *testing.T) {
	got := ForbiddenRecipients(MailRecipients{To: []string{"a@example.test"}, Cc: []string{"b@ok.test"}},
		[]string{"example.test; other.test"})
	if !reflect.DeepEqual(got, []string{"a@example.test"}) {
		t.Errorf("forbidden %v", got)
	}
}
