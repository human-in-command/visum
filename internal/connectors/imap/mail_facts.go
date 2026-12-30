// The Authentication-Results rule lives here, once (visum#815).

package imap

import (
	"net/mail"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// Without an authserv-id, Authentication-Results is never parsed: the topmost one may be the sender's, so DMARC reads absent. Every use goes through SourceMailFacts.Trusted.
func mailFacts(header mail.Header, flags []string, ownerAuthor, inSentFolder, invitation bool,
	authServID string) (*core.SourceMailFacts, bool) {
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
	fromOwner := ownerAuthor && (inSentFolder || facts.DMARC == core.MailDMARCPass)
	// The Bcc header is kept on the owner's sent copy only: on a received mail it is the sender's word.
	if !fromOwner {
		facts.Addresses = slices.DeleteFunc(facts.Addresses, func(r core.SourceRecipient) bool {
			return r.Role == core.MailRoleBcc
		})
	}
	return &facts, fromOwner
}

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
