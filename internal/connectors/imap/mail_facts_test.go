// Pure tests of the typed mail fields read from an IMAP message (visum#815): RFC 822 fixtures with fictional
// values, FETCH lines as text, no server and no store. The flags are read, never set: the argument lists are
// checked here, and the folder is EXAMINEd before any fetch (fetchRaw).
package imap

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var factsNow = time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC)

// rfc822 joins the header lines of a fixture, then its body, with CRLF line endings.
func rfc822(lines ...string) []byte {
	return []byte(strings.Join(lines, "\r\n") + "\r\n\r\nSynthetic body.\r\n")
}

func TestAForgedAuthenticationResultsGivesDMARCAbsent(t *testing.T) {
	// No authserv-id is configured: the header the sender wrote is never read, even with a pass in it.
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

// testAuthServID is the authserv-id a test account names, as the owner's provider stamps it.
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
	// The sender may write a pass under the named server, below the header the provider stamps on top.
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
	msg, err := ParseMessage("Sent:1", sent, nil, []string{"owner@company.example"}, "", factsNow)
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
	// Collection: FLAGS and RFC822 under EXAMINE (read-only), so no \Seen is set by the server.
	mail := fetchMailArgs("7")
	if got := mail[len(mail)-1].raw; got != "(FLAGS RFC822)" {
		t.Errorf("collection fetch: %q", got)
	}
	// History: BODY.PEEK, so no \Seen is set either.
	window := windowFetchArgs(7)
	if got := window[len(window)-1].raw; !strings.Contains(got, "FLAGS") || !strings.Contains(got, "BODY.PEEK[]") {
		t.Errorf("history fetch: %q", got)
	}
}
