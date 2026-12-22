// The mapping of the typed mail fields to their rows, and the CHECK lists of migration 55 against core's.
// Pure: no database.
package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestMessageMailChecksMatchTheVocabulary(t *testing.T) {
	flat := strings.Join(strings.Fields(sqlMessageMail), "")
	for column, values := range map[string][]string{
		"kind": core.MailKinds, "auto_submitted": core.MailAutoSubmittedValues,
		"precedence": core.MailPrecedenceValues, "unsubscribe": core.MailUnsubscribeValues,
		"importance": core.MailImportanceValues, "dmarc": core.MailDMARCValues,
		"notification_reason": core.MailNotificationReasons,
	} {
		want := column + "TEXTCHECK(" + column + "IN('" + strings.Join(values, "','") + "'))"
		if !strings.Contains(flat, want) {
			t.Errorf("%s: the CHECK of the migration is not the vocabulary %v", column, values)
		}
	}
}

func TestMailFactsRows(t *testing.T) {
	got := map[string]any{}
	for _, f := range mailFactsFields(core.SourceMailFacts{
		Kind: core.MailKindAutoReply, AutoSubmitted: core.MailAutoReplied, Precedence: core.MailPrecedenceBulk,
		Unsubscribe: core.MailUnsubscribeLink, Importance: core.MailImportanceHigh, ReadReceiptRequested: true,
		DMARC: core.MailDMARCPass, NotificationReason: core.MailReasonPush, Flagged: true,
		InReplyTo: "<one@fixture.example>",
	}) {
		got[f.Name] = f.Value
	}
	want := map[string]any{
		"kind": "auto_reply", "auto_submitted": "auto_replied", "precedence": "bulk", "unsubscribe": "link",
		"importance": "high", "read_receipt_requested": int64(1), "dmarc": "pass", "notification_reason": "push",
		"flagged": int64(1), "in_reply_to": "<one@fixture.example>", "parser_version": core.MailParserVersion,
	}
	if len(got) != len(want) {
		t.Fatalf("columns: %v", got)
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s: got %#v want %#v", name, got[name], value)
		}
	}
	// Every column of the table is written by the mapping, or is one of the four written beside it.
	for _, column := range []string{"message_id", "cree_le", "mail_list_id", "reread_state"} {
		want[column] = nil
	}
	for name := range want {
		if !strings.Contains(sqlMessageMail, "\n  "+name+" ") {
			t.Errorf("%s is not a column of message_mail", name)
		}
	}
}

func TestMailParticipantsAndPurgeTables(t *testing.T) {
	m := core.SourceMessage{
		Recipients: []core.SourceRecipient{{Mail: "a@fixture.example", Role: "to"}},
		MailFacts: &core.SourceMailFacts{Addresses: []core.SourceRecipient{
			{Mail: "b@fixture.example", Role: core.MailRoleBcc}}},
	}
	if got := mailParticipants(m); len(got) != 2 || len(m.Recipients) != 1 {
		t.Fatalf("participants: %+v", got)
	}
	purged := ""
	for _, step := range purgeSteps() {
		purged += strings.Join(step.apply, "\n") + "\n"
	}
	for _, table := range []string{"message_destinataire", "message_mail", "mail_list"} {
		if !strings.Contains(purged, "DELETE FROM "+table+" WHERE") {
			t.Errorf("the purge does not cover %s", table)
		}
	}
}
