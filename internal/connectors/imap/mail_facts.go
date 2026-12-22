// The typed mail fields of an IMAP message (visum#815): the parsed headers through the shared parser, the
// owner's \Flagged flag read from the FLAGS fetched with the mail, and the Bcc of the owner's sent copy. It
// lives beside the mail parser so that the rule on Authentication-Results sits in one place. Pure: no network,
// no store, no clock.

package imap

import (
	"net/mail"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// mailFacts reads the typed fields of an IMAP message. Without an authserv-id (IMAP_AUTHSERV_ID) the
// Authentication-Results headers are never handed to the parser: the topmost one may have been written by the
// sender, so DMARC reads absent. With one, the parser reads only the headers that carry that name, which the
// owner's provider stamps. The result still holds what the sender set: every use goes through
// core.SourceMailFacts.Trusted.
func mailFacts(header mail.Header, flags []string, fromOwner, invitation bool, authServID string) *core.SourceMailFacts {
	list := []wire.Header{}
	for name, values := range header {
		if authServID == "" && strings.EqualFold(name, "Authentication-Results") {
			continue
		}
		for _, value := range values {
			list = append(list, wire.Header{Name: name, Value: value})
		}
	}
	facts := wire.ParseMailFacts(list, wire.MailFactsOptions{AuthServID: authServID, Invitation: invitation})
	facts.Flagged = slices.ContainsFunc(flags, func(flag string) bool { return strings.EqualFold(flag, `\Flagged`) })
	// The Bcc header is kept on the owner's sent copy only: on a received mail it is the sender's word.
	if !fromOwner {
		facts.Addresses = slices.DeleteFunc(facts.Addresses, func(r core.SourceRecipient) bool {
			return r.Role == core.MailRoleBcc
		})
	}
	return &facts
}

// flagsOf reads the FLAGS list of one FETCH response line, such as `* 3 FETCH (UID 3 FLAGS (\Seen \Flagged) RFC822 {9}`.
// It returns nil when the line carries none.
func flagsOf(line string) []string {
	idx := strings.Index(strings.ToUpper(line), "FLAGS (")
	if idx < 0 {
		return nil
	}
	rest := line[idx+len("FLAGS ("):]
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return nil
	}
	return strings.Fields(rest[:end])
}
