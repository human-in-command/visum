package core

import "testing"

func TestLeaveOutSealedMails(t *testing.T) {
	person := func(mail string) SourcePerson { return SourcePerson{Mail: mail} }
	to := func(mails ...string) []SourceRecipient {
		out := []SourceRecipient{}
		for _, mail := range mails {
			out = append(out, SourceRecipient{Mail: mail, Role: "to"})
		}
		return out
	}
	const me, open, closed = "me@example.com", "open@example.com", "closed@example.com"
	cases := []struct {
		name string
		mail SourceMessage
		kept bool
	}{
		{"nobody sealed", SourceMessage{Author: person(open), Recipients: to(me)}, true},
		{"sealed author", SourceMessage{Author: person(" Closed@Example.com"), Recipients: to(me, open)}, false},
		{"sealed among others", SourceMessage{Author: person(open), Recipients: to(me, closed)}, true},
		{"owner to the sealed only", SourceMessage{FromOwner: true, Author: person(me), Recipients: to(closed)}, false},
		{"owner to both", SourceMessage{FromOwner: true, Author: person(me), Recipients: to(closed, open)}, true},
		{"blind copy to the sealed only", SourceMessage{FromOwner: true, Author: person(me),
			MailFacts: &SourceMailFacts{Addresses: []SourceRecipient{{Mail: closed, Role: MailRoleBcc}}}}, false},
		{"sealed stored message", SourceMessage{Ref: "stored", Author: person(open), Recipients: to(me)}, false},
	}
	for _, c := range cases {
		got := LeaveOutSealedMails([]SourceMessage{c.mail}, []string{closed}, []string{me}, map[string]bool{"stored": true})
		if (len(got) == 1) != c.kept {
			t.Errorf("%s: kept %d", c.name, len(got))
		}
	}
}

func TestLeaveOutSealedRecipientsNamedInAnyOrder(t *testing.T) {
	kept := LeaveOutSealedRecipients([]SourceRecipient{
		{Mail: "closed, sam", Name: "Closed, Sam"}, {Name: "Closed Sam"}, {Name: "Sam"},
		{Mail: "open@example.com", Name: "Closed Sam"},
	}, nil, []string{"Sam Closed"})
	if len(kept) != 2 || kept[0].Name != "Sam" || kept[1].Mail != "open@example.com" {
		t.Errorf("kept %v", kept)
	}
}
