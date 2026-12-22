// What the sender sets counts only with a DMARC pass (visum#811).
package core

import (
	"reflect"
	"testing"
)

func TestMailFactsTrusted(t *testing.T) {
	sent := SourceMailFacts{
		Kind: MailKindAutoReply, AutoSubmitted: MailAutoReplied, Precedence: MailPrecedenceBulk,
		ListID: "list.fixture.example", Unsubscribe: MailUnsubscribeLink, Importance: MailImportanceHigh,
		ReadReceiptRequested: true, DMARC: MailDMARCPass, NotificationReason: MailReasonPush, Flagged: true,
		Addresses: []SourceRecipient{{Mail: "a@fixture.example", Role: MailRoleBcc}}, InReplyTo: "<one@fixture.example>",
	}
	if got := sent.Trusted(); !reflect.DeepEqual(got, sent) {
		t.Fatalf("pass keeps the fields: %+v", got)
	}
	for _, verdict := range []string{MailDMARCFail, MailDMARCNone, MailAbsent, ""} {
		in := sent
		in.DMARC = verdict
		want := SourceMailFacts{
			Kind: MailAbsent, AutoSubmitted: MailAbsent, Precedence: MailAbsent, Unsubscribe: MailAbsent,
			Importance: MailAbsent, DMARC: verdict, NotificationReason: MailAbsent, Flagged: true,
			Addresses: sent.Addresses, InReplyTo: sent.InReplyTo,
		}
		if got := in.Trusted(); !reflect.DeepEqual(got, want) {
			t.Errorf("dmarc %q: %+v", verdict, got)
		}
		in.Kind = MailKindInvitation
		if got := in.Trusted().Kind; got != MailKindInvitation {
			t.Errorf("an invitation stays one: %q", got)
		}
	}
}
