package core

import (
	"slices"
	"testing"
)

func TestWriteAddress(t *testing.T) {
	for _, c := range []struct {
		raw, want string
		ok        bool
	}{
		{" Ida@Example.com\x1f", "ida@example.com", true},
		{"ida+tag@sub.example.com", "ida+tag@sub.example.com", true},
		{"", "", false},
		{"nope", "", false},
		{"ida@example", "", false},
		{"ida@@example.com", "", false},
		{"ida@example.com, eve@example.com", "", false},
		{"Ida <ida@example.com>", "", false},
		{"ida\u00a0x@example.com", "", false},
		{"ida\u2028@example.com", "", false},
		{"ida@example.com\r\nBcc: eve@example.com", "", false},
		{"ida\x00@example.com", "", false},
		{"ida@example.com.", "", false},
		{"ida\xff@example.com", "", false},
	} {
		if got, ok := writeAddress(c.raw); got != c.want || ok != c.ok {
			t.Errorf("writeAddress(%+q) = %q, %v, want %q, %v", c.raw, got, ok, c.want, c.ok)
		}
	}
	if domain, ok := writeDomain("Ida@Sub.Example.com"); domain != "sub.example.com" || !ok {
		t.Errorf("domain %q, %v", domain, ok)
	}
	if domain, ok := writeDomain("nope"); domain != "" || ok {
		t.Errorf("domain of no address: %q, %v", domain, ok)
	}
}

func TestResolveMailRecipients(t *testing.T) {
	owner := []string{" Me@x.example"}
	sender := &OriginalMail{ID: 7, AuthorMail: "Ida@x.example"}
	for _, c := range []struct {
		name            string
		draft           MailDraftRecipients
		to, cc, bcc     []string
		errors, removed int
	}{
		{"every role", MailDraftRecipients{Operation: MailCreate, Declared: MailRecipients{
			To: []string{"A@x.example", "a@x.example", "b@x.example"}, Cc: []string{"b@x.example", "me@x.example", "c@x.example"},
			Bcc: []string{"c@x.example", "me@x.example", "d@x.example"}}},
			[]string{"a@x.example", "b@x.example"}, []string{"c@x.example"}, []string{"d@x.example"}, 0, 4},
		{"reply to the sender", MailDraftRecipients{Operation: MailReply, Original: sender}, []string{"ida@x.example"}, nil, nil, 0, 0},
		{"reply to somebody else", MailDraftRecipients{Operation: MailReply, Original: sender, Declared: MailRecipients{To: []string{"lou@x.example"}}},
			[]string{"lou@x.example"}, nil, nil, 0, 0},
		{"owner as a primary recipient", MailDraftRecipients{Operation: MailCreate, Declared: MailRecipients{To: []string{"me@x.example"}}},
			[]string{"me@x.example"}, nil, nil, 0, 0},

		{"reply to a mail of the owner", MailDraftRecipients{Operation: MailReply, Original: &OriginalMail{AuthorMail: "ida@x.example", FromOwner: true}}, nil, nil, nil, 1, 0},
		{"reply to an address of the owner", MailDraftRecipients{Operation: MailReply, Original: &OriginalMail{AuthorMail: "ME@x.example"}}, nil, nil, nil, 1, 0},
		{"reply to an unknown sender", MailDraftRecipients{Operation: MailReply, Original: &OriginalMail{}}, nil, nil, nil, 1, 0},
		{"reply to nothing", MailDraftRecipients{Operation: MailReply}, nil, nil, nil, 1, 0},
		{"forward to nobody", MailDraftRecipients{Operation: MailForward, Original: sender}, nil, nil, nil, 1, 0},
		{"new mail to a copy only", MailDraftRecipients{Operation: MailCreate, Declared: MailRecipients{Cc: []string{"a@x.example"}}}, nil, []string{"a@x.example"}, nil, 1, 0},
		{"address that does not read", MailDraftRecipients{Operation: MailCreate, Declared: MailRecipients{To: []string{"a@x.example"}, Bcc: []string{"nope"}}}, nil, nil, nil, 1, 0},
		{"operation nobody knows", MailDraftRecipients{Operation: "envoyer", Declared: MailRecipients{To: []string{"a@x.example"}}}, nil, nil, nil, 1, 0},
		{"no operation", MailDraftRecipients{Declared: MailRecipients{To: []string{"a@x.example"}}}, nil, nil, nil, 1, 0},
	} {
		c.draft.Owner = owner
		got := ResolveMailRecipients(c.draft, mustTranslator(t, "en"))
		if !slices.Equal(got.To, c.to) || !slices.Equal(got.Cc, c.cc) || !slices.Equal(got.Bcc, c.bcc) ||
			len(got.Errors) != c.errors || len(got.Removed) != c.removed {
			t.Errorf("%s: %+v", c.name, got)
		}
		for _, text := range append(got.Errors, got.Removed...) {
			checkSentence(t, c.name, text)
		}
	}
}

func TestBlocklistRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name, address string
		patterns      []string
		want          int
	}{
		{"address", "eve@bad.example", []string{"EVE@bad.example"}, 1},
		{"another address", "ida@bad.example", []string{"eve@bad.example"}, 0},
		{"domain", "eve@bad.example", []string{"bad.example"}, 1},
		{"domain with its sign", "eve@bad.example", []string{"@bad.example"}, 1},
		{"domain with two signs", "eve@bad.example", []string{"@@bad.example"}, 1},
		{"subdomain", "eve@mail.bad.example", []string{"@bad.example"}, 1},
		{"domain that ends the same", "eve@notbad.example", []string{"bad.example"}, 0},
		{"one setting, several patterns", "eve@bad.example", []string{"x.example; bad.example"}, 1},
		{"two patterns, one refusal", "eve@bad.example", []string{"bad.example", "eve@bad.example"}, 1},
		{"address in capitals", " EVE@BAD.example ", []string{"bad.example"}, 1},
		{"nothing to block", "eve@bad.example", []string{"", " ", "@", ","}, 0},
	} {
		for _, recipients := range []MailRecipients{{To: []string{c.address}}, {Cc: []string{c.address}}, {Bcc: []string{c.address}}} {
			got := BlocklistRefusals(recipients, c.patterns, tr)
			if len(got) != c.want {
				t.Errorf("%s: %d refusals, want %d", c.name, len(got), c.want)
			}
			for _, r := range got {
				checkRefusals(t, c.name, []Refusal{r}, CodeRecipientForbidden)
			}
		}
	}
}

func TestCompareMailRecipients(t *testing.T) {
	declared := MailRecipients{To: []string{"b@x.example", "a@x.example"}}
	if got := CompareMailRecipients(declared, MailRecipients{To: []string{"A@x.example ", "b@x.example", "b@x.example"}}); len(got) != 0 {
		t.Errorf("the same recipients differ: %+v", got)
	}
	actual := MailRecipients{To: []string{"a@x.example"}, Cc: []string{"Odd One"}, Bcc: []string{"c@x.example"}}
	got := CompareMailRecipients(declared, actual)
	if len(got) != 3 || got[0].Role != "to" || !slices.Equal(got[0].Missing, []string{"b@x.example"}) || len(got[0].Extra) != 0 ||
		got[1].Role != "cc" || !slices.Equal(got[1].Extra, []string{"odd one"}) ||
		got[2].Role != "bcc" || !slices.Equal(got[2].Extra, []string{"c@x.example"}) {
		t.Errorf("gaps %+v", got)
	}
	actual.Cc = nil
	const want = "declared: to=a@x.example,b@x.example cc=- bcc=-; draft as read back: to=a@x.example cc=- bcc=c@x.example"
	if text := DescribeRecipientGap(declared, actual, mustTranslator(t, "en")); text != want {
		t.Errorf("gap told as %q, want %q", text, want)
	}
}
