package core

import (
	"errors"
	"strings"
	"testing"
)

// oneRecipient is the recipients of the simplest mail, allRoles the ones of a mail with every role.
var (
	oneRecipient = MailRecipients{To: []string{"ida@example.com"}}
	allRoles     = MailRecipients{To: []string{"zoe@example.com", "ida@example.com"}, Cc: []string{"lou@example.org"}, Bcc: []string{"archive@example.org"}}
)

// TestSealMail holds the seals `mail.hash_mail` gives to the same mails.
func TestSealMail(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	plan, capital, other := MailFile{Name: "plan.pdf", Size: 1200, Seal: a}, MailFile{Name: "Plan.pdf", Size: 90, Seal: b}, MailFile{Name: "plan.pdf", Size: 300, Seal: b}
	logo := MailFile{Name: "logo", Size: 512, Seal: b, ContentID: "img-f56da9f78e59ad9a@inline"}
	accent := MailFile{Name: "a\u00e9", Size: 7, Seal: a, ContentID: "img-afb45d2d96031512@inline"}
	for _, c := range []struct {
		name string
		mail MailContent
		want string
	}{
		{"plain", MailContent{Subject: "Budget", Recipients: oneRecipient}, "acfeeb9c26243c6dd8b16070fbdd30e32691592987fb93f1786af96c3313468e"},
		{"operation is not in the seal", MailContent{Operation: MailReply, Subject: "Budget", Recipients: oneRecipient}, "acfeeb9c26243c6dd8b16070fbdd30e32691592987fb93f1786af96c3313468e"},
		{"empty", MailContent{}, "475626d52c295c3bd675d0052a214e5abd276c59c246d61687772635822d5e76"},
		{"unicode", MailContent{Subject: "Re: \u00c9t\u00e9 — \U0001f916", Recipients: oneRecipient}, "87d0604035bc39638be389d3012d21feddebe4c8b9e0e459809235d561f1ba4a"},
		{"all roles", MailContent{Subject: "Budget", Recipients: allRoles}, "fe4597c120ec45e9706f89085aa4b7c3990bcb118981da88e19f4ac115d0f662"},
		{"attachments", MailContent{Subject: "Budget", Recipients: oneRecipient, Files: []MailFile{plan, capital, other}}, "0e99f984c769a7f0bff0ea9013b6deab40de27f490151b3d4292e9d9c5dbf53e"},
		{"attachments in another order", MailContent{Subject: "Budget", Recipients: oneRecipient, Files: []MailFile{other, plan, capital}}, "0e99f984c769a7f0bff0ea9013b6deab40de27f490151b3d4292e9d9c5dbf53e"},
		{"images", MailContent{Subject: "Budget", Recipients: oneRecipient, Files: []MailFile{accent, plan, logo}}, "20d00ca6843703fb5af72dd7f3db3b4afa0feab4904af926518a949cde785fd9"},
		{"subject with a line", MailContent{Subject: "Budget\nto=x", Recipients: oneRecipient}, "f108eae4f039fe7e38cd8a62e725086a669ccb9b07664b82c0aadd65e4bb6c98"},
		{"subject that is not valid UTF-8", MailContent{Subject: "\xff", Recipients: oneRecipient}, ""},
	} {
		if got := SealMail(c.mail); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestSealBytes(t *testing.T) {
	for content, want := range map[string]string{
		"\x89PNG": "0f4636c78f65d3639ece5a064b5ae753e3408614a14fb18ab4d7540d2c248543",
		"":        "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	} {
		if got := SealBytes([]byte(content)); got != want {
			t.Errorf("SealBytes(%q) = %s, want %s", content, got, want)
		}
	}
}

func TestMailBindingRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	plan := MailFile{Name: "plan.pdf", Size: 1200, Seal: strings.Repeat("a", 64)}
	mail := MailContent{Operation: MailCreate, Subject: "Budget", Recipients: allRoles, Files: []MailFile{plan}}
	confirmed := &ConfirmedMail{MailContent: mail, Seal: SealMail(mail)}
	for _, c := range []struct {
		name   string
		change func(*MailContent)
		want   []string
	}{
		{"the confirmed one", func(*MailContent) {}, nil},
		{"another operation", func(m *MailContent) { m.Operation = MailReply }, []string{CodePreflightActionDifferent}},
		{"one recipient fewer", func(m *MailContent) { m.Recipients.To = m.Recipients.To[:1] }, []string{CodePreflightRecipientsDifferent}},
		{"no copy", func(m *MailContent) { m.Recipients.Cc = nil }, []string{CodePreflightRecipientsDifferent}},
		{"no blind copy", func(m *MailContent) { m.Recipients.Bcc = nil }, []string{CodePreflightRecipientsDifferent}},
		{"a blind copy made visible", func(m *MailContent) {
			m.Recipients.Cc, m.Recipients.Bcc = append([]string{"archive@example.org"}, m.Recipients.Cc...), nil
		}, []string{CodePreflightRecipientsDifferent}},
		{"another subject", func(m *MailContent) { m.Subject = "budget" }, []string{CodePreflightSubjectDifferent}},
		{"one more space", func(m *MailContent) { m.Subject = "Budget " }, []string{CodePreflightSubjectDifferent}},
		{"no file", func(m *MailContent) { m.Files = nil }, []string{CodePreflightAttachmentsDifferent}},
		{"another file", func(m *MailContent) {
			m.Files = []MailFile{{Name: "plan.pdf", Size: 1200, Seal: strings.Repeat("b", 64)}}
		}, []string{CodePreflightAttachmentsDifferent}},
		{"a file put in the body", func(m *MailContent) {
			m.Files = []MailFile{{Name: plan.Name, Size: plan.Size, Seal: plan.Seal, ContentID: "img-1@inline"}}
		}, []string{CodePreflightMailDifferent}},
		{"everything", func(m *MailContent) { *m = MailContent{} }, []string{CodePreflightActionDifferent, CodePreflightRecipientsDifferent,
			CodePreflightSubjectDifferent, CodePreflightAttachmentsDifferent}},
	} {
		changed := mail
		c.change(&changed)
		got := MailBindingRefusals(confirmed, changed, tr)
		checkRefusals(t, c.name, got, c.want...)
		for _, r := range got {
			if !r.RuleFirst || r.Rule != preflightRule {
				t.Errorf("%s: refusal %s RuleFirst=%v Rule=%q, want true / %q", c.name, r.Code, r.RuleFirst, r.Rule, preflightRule)
			}
		}
	}
	for name, got := range map[string][]Refusal{
		"no pre-flight":           MailBindingRefusals(nil, mail, tr),
		"pre-flight of a message": MailBindingRefusals(&ConfirmedMail{}, MailContent{}, tr),
		"no seal":                 MailBindingRefusals(&ConfirmedMail{MailContent: mail}, mail, tr),
		"seal of another mail":    MailBindingRefusals(&ConfirmedMail{MailContent: mail, Seal: SealText("x")}, mail, tr),
	} {
		want := CodePreflightMailDifferent
		if name == "no pre-flight" || name == "pre-flight of a message" {
			want = CodePreflightNotMail
		}
		checkRefusals(t, name, got, want)
		for _, r := range got {
			if !r.RuleFirst || r.Rule != preflightRule {
				t.Errorf("%s: refusal %s RuleFirst=%v Rule=%q, want true / %q", name, r.Code, r.RuleFirst, r.Rule, preflightRule)
			}
		}
	}
}

// TestMailReservationKey holds the keys `mail.cle_reservation` gives.
func TestMailReservationKey(t *testing.T) {
	create := func(subject string) MailContent {
		return MailContent{Operation: MailCreate, Subject: subject, Recipients: oneRecipient}
	}
	for _, c := range []struct {
		mail     MailContent
		message  *int64
		textSeal string
		want     string
	}{
		{MailContent{Operation: MailReply, Recipients: oneRecipient}, ptr(int64(7)), "", "repondre|7|ca10099129abb72a07463f88"},
		{MailContent{Operation: MailReply, Recipients: allRoles}, ptr(int64(7)), "", "repondre|7|90550e133e3c99d52da4341b"},
		{MailContent{Operation: MailForward, Subject: "x", Recipients: allRoles}, ptr(int64(7)), "y", "transferer|7|90550e133e3c99d52da4341b"}, //nolint:misspell // stored key shared with Python
		{create("Budget"), nil, SealText("Good evening"), "creer|-|ca10099129abb72a07463f88|bdd5197e45f21fc3"},
		{create("Budget"), nil, SealText("Hi"), "creer|-|ca10099129abb72a07463f88|18fa3ae05cf4a75d"},
		{create("\u00c9t\u00e9"), nil, "", "creer|-|ca10099129abb72a07463f88|d04971e3b5dca135"},
	} {
		if got, err := MailReservationKey(c.mail, c.message, c.textSeal); err != nil || got != c.want {
			t.Errorf("reservation key %q, %v, want %q", got, err, c.want)
		}
	}
	for name, mail := range map[string]MailContent{
		"no operation":         {Recipients: oneRecipient},
		"unknown operation":    {Operation: "envoyer", Recipients: oneRecipient},
		"invalid UTF-8":        create("\xff"),
		"invalid UTF-8 to who": {Operation: MailReply, Recipients: MailRecipients{To: []string{"\xff"}}},
	} {
		if got, err := MailReservationKey(mail, nil, ""); !errors.Is(err, ErrUnsealable) || got != "" {
			t.Errorf("%s: key %q, %v", name, got, err)
		}
	}
}
