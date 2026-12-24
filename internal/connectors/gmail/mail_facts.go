// The typed fields of a Gmail mail (visum#813).

package gmail

import (
	"slices"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// Only its Authentication-Results count for DMARC.
const gmailAuthServID = "mx.google.com"

// The sender's values are not trusted: every use goes through core.SourceMailFacts.Trusted.
func mailFacts(raw gmailMessage, meetingType string) *core.SourceMailFacts {
	list := []wire.Header{}
	if raw.Payload != nil {
		for _, h := range raw.Payload.Headers {
			list = append(list, wire.Header{Name: h.Name, Value: h.Value})
		}
	}
	facts := wire.ParseMailFacts(list, wire.MailFactsOptions{
		AuthServID: gmailAuthServID,
		Invitation: meetingType != "",
	})
	facts.Flagged = slices.Contains(raw.LabelIDs, "STARRED")
	// The Bcc header exists only on the owner's sent copy: a Bcc on a received mail is the sender's word.
	if !slices.Contains(raw.LabelIDs, "SENT") {
		facts.Addresses = slices.DeleteFunc(facts.Addresses, func(r core.SourceRecipient) bool {
			return r.Role == core.MailRoleBcc
		})
	}
	return &facts
}
