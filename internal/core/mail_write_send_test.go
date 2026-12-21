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
