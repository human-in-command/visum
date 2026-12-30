package gmail

import (
	"errors"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func noPartFetch(string) (string, error) {
	return "", errors.New("no part fetch in a unit test")
}

func fixtureMail(labels []string, pairs ...string) gmailMessage {
	headers := []gmailHeader{}
	for i := 0; i+1 < len(pairs); i += 2 {
		headers = append(headers, gmailHeader{Name: pairs[i], Value: pairs[i+1]})
	}
	return gmailMessage{
		ID:           "fixture-1",
		ThreadID:     "fixture-thread",
		LabelIDs:     labels,
		InternalDate: "1768377662000",
		Payload: &gmailPart{
			MimeType: "text/plain",
			Headers:  headers,
			Body:     &gmailBody{Size: 4, Data: b64url("text")},
		},
	}
}

func factsOf(t *testing.T, raw gmailMessage) core.SourceMailFacts {
	t.Helper()
	msg, err := parseMessage(raw, nil, noPartFetch)
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if msg.MailFacts == nil {
		t.Fatal("a mail carries no typed fields")
	}
	return *msg.MailFacts
}

const passed = "mx.google.com; spf=pass smtp.mailfrom=example.test; dmarc=pass header.from=example.test"

func TestForgeNotificationKeepsItsReasonWhenDMARCPasses(t *testing.T) {
	raw := fixtureMail([]string{"INBOX"},
		"From", "Forge <notifications@github.com>",
		"Cc", "Repo <repo@noreply.github.com>, mention <mention@noreply.github.com>",
		"Authentication-Results", passed,
	)
	facts := factsOf(t, raw)
	if facts.NotificationReason != core.MailReasonMentioned {
		t.Errorf("reason %q", facts.NotificationReason)
	}
	if trusted := facts.Trusted(); trusted.NotificationReason != core.MailReasonMentioned {
		t.Errorf("a passing forge mail loses its reason: %q", trusted.NotificationReason)
	}
}

func TestMailingListFactsAreTrustedOnlyWithDMARC(t *testing.T) {
	headers := []string{
		"From", "Newsletter <news@example.test>",
		"List-Id", "Fixture News <news.example.test>",
		"Precedence", "bulk",
		"List-Unsubscribe", "<https://lists.example.test/unsubscribe?id=1>",
		"List-Unsubscribe-Post", "List-Unsubscribe=One-Click",
		"Importance", "low",
	}
	passing := factsOf(t, fixtureMail(nil, append(slices.Clone(headers), "Authentication-Results", passed)...))
	if passing.ListID != "news.example.test" || passing.Precedence != core.MailPrecedenceBulk ||
		passing.Unsubscribe != core.MailUnsubscribeOneClick || passing.Importance != core.MailImportanceLow {
		t.Errorf("list facts: %+v", passing)
	}
	if trusted := passing.Trusted(); trusted.ListID != "news.example.test" || trusted.Unsubscribe != core.MailUnsubscribeOneClick {
		t.Errorf("a passing list mail loses its facts: %+v", trusted)
	}
	unverified := factsOf(t, fixtureMail(nil, headers...))
	if unverified.DMARC != core.MailAbsent {
		t.Errorf("dmarc without a provider verdict: %q", unverified.DMARC)
	}
	if trusted := unverified.Trusted(); trusted.ListID != "" || trusted.Precedence != core.MailAbsent ||
		trusted.Unsubscribe != core.MailAbsent {
		t.Errorf("an unverified list mail is trusted: %+v", trusted)
	}
}

func TestBounceIsADeliveryReport(t *testing.T) {
	raw := fixtureMail([]string{"INBOX"},
		"From", "Mailer Daemon <postmaster@example.test>",
		"Content-Type", "multipart/report; report-type=delivery-status; boundary=\"b1\"",
		"Authentication-Results", passed,
	)
	if got := factsOf(t, raw).Kind; got != core.MailKindDeliveryReport {
		t.Errorf("kind %q", got)
	}
}

func TestAutoReplyIsRecognised(t *testing.T) {
	raw := fixtureMail([]string{"INBOX"},
		"From", "Camille Demo <camille.demo@example.test>",
		"Auto-Submitted", "auto-replied",
		"Authentication-Results", passed,
	)
	facts := factsOf(t, raw)
	if facts.Kind != core.MailKindAutoReply || facts.AutoSubmitted != core.MailAutoReplied {
		t.Errorf("auto-reply facts: kind %q, auto-submitted %q", facts.Kind, facts.AutoSubmitted)
	}
}

func TestPersonalMailLinksTheMailItAnswers(t *testing.T) {
	raw := fixtureMail([]string{"INBOX", "STARRED"},
		"From", "Alex Sample <alex@example.test>",
		"Message-ID", "<reply-2@example.test>",
		"In-Reply-To", "<first@example.test>",
		"Authentication-Results", passed,
	)
	msg, err := parseMessage(raw, nil, noPartFetch)
	if err != nil {
		t.Fatalf("parseMessage: %v", err)
	}
	if msg.ReplyToRef != "<first@example.test>" || msg.InternetMessageID != "<reply-2@example.test>" {
		t.Errorf("reply link %q, message id %q", msg.ReplyToRef, msg.InternetMessageID)
	}
	if msg.MailFacts.Kind != core.MailKindOrdinary || !msg.MailFacts.Flagged {
		t.Errorf("personal mail facts: %+v", msg.MailFacts)
	}
}

func TestNoReplyLinkWithoutInReplyTo(t *testing.T) {
	msg, err := parseMessage(fixtureMail([]string{"INBOX"}, "From", "Alex Sample <alex@example.test>"), nil, noPartFetch)
	if err != nil || msg.ReplyToRef != "" {
		t.Errorf("reply link %q, err %v", msg.ReplyToRef, err)
	}
}

func TestAnAuthenticationResultsFromAnotherServerIsNotRead(t *testing.T) {
	raw := fixtureMail([]string{"INBOX"},
		"From", "Alex Sample <alex@example.test>",
		"Authentication-Results", "sender.example.test; dmarc=pass header.from=example.test",
	)
	if got := factsOf(t, raw).DMARC; got != core.MailAbsent {
		t.Errorf("a sender's own verdict was read: %q", got)
	}
}

func TestBccIsReadOnlyOnTheSentCopy(t *testing.T) {
	headers := []string{"From", "Camille Demo <camille.demo@example.test>", "Bcc", "Robin Trial <robin@example.test>"}
	hasBcc := func(f core.SourceMailFacts) bool {
		return slices.ContainsFunc(f.Addresses, func(r core.SourceRecipient) bool {
			return r.Role == core.MailRoleBcc && r.Mail == "robin@example.test"
		})
	}
	if sent := factsOf(t, fixtureMail([]string{"SENT"}, headers...)); !hasBcc(sent) {
		t.Errorf("the sent copy's Bcc is missing: %+v", sent.Addresses)
	}
	if received := factsOf(t, fixtureMail([]string{"INBOX"}, headers...)); hasBcc(received) {
		t.Errorf("a received mail's Bcc is read: %+v", received.Addresses)
	}
}

func TestFromOwnerFollowsTheSentLabel(t *testing.T) {
	const owner = "camille@example.test"
	for _, c := range []struct {
		label string
		want  bool
	}{{"INBOX", false}, {"SENT", true}} {
		msg, err := parseMessage(gmailMessage{
			ID:       "m1",
			LabelIDs: []string{c.label},
			Payload:  &gmailPart{Headers: []gmailHeader{{Name: "From", Value: "Camille <" + owner + ">"}}},
		}, []string{owner}, nil)
		if err != nil {
			t.Fatalf("parseMessage: %v", err)
		}
		if msg.FromOwner != c.want {
			t.Errorf("%s: FromOwner=%v, want %v", c.label, msg.FromOwner, c.want)
		}
	}
}
