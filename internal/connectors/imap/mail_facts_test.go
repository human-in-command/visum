package imap

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

var factsNow = time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC)

func rfc822(lines ...string) []byte {
	return []byte(strings.Join(lines, "\r\n") + "\r\n\r\nSynthetic body.\r\n")
}

func TestAForgedAuthenticationResultsGivesDMARCAbsent(t *testing.T) {
	raw := rfc822(
		"From: Alex Sample <alex@example.test>",
		"To: Camille Demo <camille.demo@example.test>",
		"Subject: Forged",
		"Precedence: bulk",
		"Authentication-Results: mx.example.test; dmarc=pass header.from=example.test",
	)
	msg, err := ParseMessage("INBOX:10", raw, nil, []string{"owner@company.example"}, "", factsNow)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.MailFacts == nil || msg.MailFacts.DMARC != core.MailAbsent {
		t.Fatalf("dmarc of a forged header: %+v", msg.MailFacts)
	}
	if trusted := msg.MailFacts.Trusted(); trusted.Precedence != core.MailAbsent {
		t.Errorf("a forged precedence is trusted: %q", trusted.Precedence)
	}
}

func TestAPassingDMARCWithoutAServerNamedIsStillAbsent(t *testing.T) {
	raw := rfc822(
		"From: Alex Sample <alex@example.test>",
		"Authentication-Results: owner.example.test; dmarc=pass header.from=example.test",
		"Authentication-Results: mx.example.test; dmarc=fail header.from=example.test",
	)
	msg, err := ParseMessage("INBOX:11", raw, nil, []string{"owner@company.example"}, "", factsNow)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.MailFacts.DMARC != core.MailAbsent {
		t.Errorf("dmarc read from a header: %q", msg.MailFacts.DMARC)
	}
}

const testAuthServID = "mx.example.test"

func TestTheNamedServersVerdictIsReadAndTrustsTheSenderFields(t *testing.T) {
	raw := rfc822(
		"From: Alex Sample <alex@example.test>",
		"Precedence: bulk",
		"Authentication-Results: mx.example.test; dmarc=pass header.from=example.test",
	)
	msg, err := ParseMessage("INBOX:20", raw, nil, []string{"owner@company.example"}, testAuthServID, factsNow)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.MailFacts.DMARC != core.MailDMARCPass {
		t.Errorf("dmarc of the named server: %q, want pass", msg.MailFacts.DMARC)
	}
	if trusted := msg.MailFacts.Trusted(); trusted.Precedence != core.MailPrecedenceBulk {
		t.Errorf("a passing sender field is not trusted: %q", trusted.Precedence)
	}
}

func TestAVerdictUnderAnotherNameIsIgnoredWhenOneIsNamed(t *testing.T) {
	raw := rfc822(
		"From: Alex Sample <alex@example.test>",
		"Authentication-Results: owner.example.test; dmarc=pass header.from=example.test",
	)
	msg, err := ParseMessage("INBOX:21", raw, nil, []string{"owner@company.example"}, testAuthServID, factsNow)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.MailFacts.DMARC != core.MailAbsent {
		t.Errorf("dmarc read from another server: %q", msg.MailFacts.DMARC)
	}
}

func TestTheTopmostHeaderOfTheNamedServerDecides(t *testing.T) {
	raw := rfc822(
		"From: Alex Sample <alex@example.test>",
		"Authentication-Results: owner.example.test; dmarc=pass header.from=example.test",
		"Authentication-Results: mx.example.test; dmarc=fail header.from=example.test",
		"Authentication-Results: mx.example.test; dmarc=pass header.from=example.test",
	)
	msg, err := ParseMessage("INBOX:22", raw, nil, []string{"owner@company.example"}, testAuthServID, factsNow)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.MailFacts.DMARC != core.MailDMARCFail {
		t.Errorf("dmarc: %q, want the topmost named header (fail)", msg.MailFacts.DMARC)
	}
}

func TestFlaggedComesFromTheFetchedFlags(t *testing.T) {
	raw := rfc822("From: Alex Sample <alex@example.test>", "Subject: Starred")
	for _, c := range []struct {
		flags []string
		want  bool
	}{
		{[]string{`\Seen`, `\Flagged`}, true},
		{[]string{`\flagged`}, true},
		{[]string{`\Seen`}, false},
		{nil, false},
	} {
		msg, err := ParseMessage("INBOX:12", raw, c.flags, []string{"owner@company.example"}, "", factsNow)
		if err != nil {
			t.Fatalf("ParseMessage: %v", err)
		}
		if msg.MailFacts.Flagged != c.want {
			t.Errorf("flags %v: flagged %v, want %v", c.flags, msg.MailFacts.Flagged, c.want)
		}
	}
}

func TestFlagsOfReadsTheFlagsOfAFetchLine(t *testing.T) {
	if got := flagsOf(`* 3 FETCH (UID 3 FLAGS (\Seen \Flagged) RFC822 {9}`); !slices.Equal(got, []string{`\Seen`, `\Flagged`}) {
		t.Errorf("flags: %v", got)
	}
	if got := flagsOf(`* 3 FETCH (UID 3 FLAGS () RFC822 {9}`); len(got) != 0 {
		t.Errorf("empty flags: %v", got)
	}
	if got := flagsOf(`* 3 FETCH (UID 3 RFC822 {9}`); got != nil {
		t.Errorf("no flags: %v", got)
	}
}

func TestBccIsKeptOnlyOnTheOwnersSentCopy(t *testing.T) {
	hasBcc := func(msg core.SourceMessage) bool {
		return slices.ContainsFunc(msg.MailFacts.Addresses, func(r core.SourceRecipient) bool {
			return r.Role == core.MailRoleBcc && r.Mail == "robin@example.test"
		})
	}
	sent := rfc822(
		"From: Owner <owner@company.example>",
		"To: Alex Sample <alex@example.test>",
		"Bcc: Robin Trial <robin@example.test>",
	)
	msg, err := parseMessage("Sent:1", sent, nil, []string{"owner@company.example"}, "", factsNow, false, true)
	if err != nil || !hasBcc(msg) {
		t.Errorf("the sent copy's Bcc is missing: %v %+v", err, msg.MailFacts)
	}
	received := rfc822(
		"From: Alex Sample <alex@example.test>",
		"To: Owner <owner@company.example>",
		"Bcc: Robin Trial <robin@example.test>",
	)
	msg, err = ParseMessage("INBOX:2", received, nil, []string{"owner@company.example"}, "", factsNow)
	if err != nil || hasBcc(msg) {
		t.Errorf("a received mail's Bcc is read: %v %+v", err, msg.MailFacts)
	}
}

func TestABounceIsADeliveryReport(t *testing.T) {
	raw := rfc822(
		"From: Mailer Daemon <postmaster@example.test>",
		"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b1\"",
	)
	msg, err := ParseMessage("INBOX:3", raw, nil, []string{"owner@company.example"}, "", factsNow)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.MailFacts.Kind != core.MailKindDeliveryReport {
		t.Errorf("kind %q", msg.MailFacts.Kind)
	}
}

func TestTheFetchesAskForFlagsAndNeverBodyWithoutPeek(t *testing.T) {
	mail := fetchMailArgs("7")
	if got := mail[len(mail)-1].raw; got != "(FLAGS RFC822)" {
		t.Errorf("collection fetch: %q", got)
	}
	window := windowFetchArgs(7)
	if got := window[len(window)-1].raw; !strings.Contains(got, "FLAGS") || !strings.Contains(got, "BODY.PEEK[]") {
		t.Errorf("history fetch: %q", got)
	}
}

func TestFromOwnerFollowsTheSentFolderOrADMARCPass(t *testing.T) {
	a := &Adapter{clock: contracttest.Clock{}, cfg: config{
		imapFolder: "INBOX", imapSent: "Sent", fromEmail: "owner@company.example",
	}}
	authResult := func(verdict string) string {
		return "Authentication-Results: " + testAuthServID + "; dmarc=" + verdict + " header.from=company.example"
	}
	for _, c := range []struct {
		name, ref, authServID, header string
		want                          bool
	}{
		{"inbox without a named server", "INBOX:1", "", authResult("pass"), false},
		{"sent folder", "Sent:1", "", "", true},
		{"versioned sent folder", VersionedFolder("Sent", "7") + ":1", "", "", true},
		{"inbox with a pass", "INBOX:1", testAuthServID, authResult("pass"), true},
		{"inbox with a fail", "INBOX:1", testAuthServID, authResult("fail"), false},
	} {
		headers := []string{"From: Owner <owner@company.example>"}
		if c.header != "" {
			headers = append([]string{c.header}, headers...)
		}
		a.cfg.authServID = c.authServID
		msg, err := a.parseFetched(c.ref, fetchedMail{raw: rfc822(headers...)})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if msg.FromOwner != c.want {
			t.Errorf("%s: FromOwner=%v, want %v", c.name, msg.FromOwner, c.want)
		}
	}
}
