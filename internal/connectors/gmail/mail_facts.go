// The typed mail fields of a Gmail message (visum#813): the headers and labels that the format=full
// response already carries, read by the shared wire parser, plus the owner's flag and the Bcc of the sent
// copy. It exists so that parse.go stays under its size limit and the mapping is tested on its own. Pure:
// no request, no store, no clock.

package gmail

import (
	"slices"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// gmailAuthServID is the authserv-id Google writes on every mail it receives. Only its Authentication-Results
// count for DMARC: a result a sender wrote under another authserv-id is never read.
const gmailAuthServID = "mx.google.com"

// mailFacts reads the typed fields of a Gmail message. The result still holds what the sender set: every use
// goes through core.SourceMailFacts.Trusted. meetingType is the iCalendar method found inline, "" if none.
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
