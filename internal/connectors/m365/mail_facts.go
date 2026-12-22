// The typed fields of a mail of Graph (visum#814): its headers go through the shared parser, and what Graph
// states in a field of its own wins over them. Pure: no call is made here.

package m365

import (
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

// flagSet is the flag status of a mail the owner flagged: "complete" and "notFlagged" are not flagged.
const flagSet = "flagged"

// graphHeader is one entry of `internetMessageHeaders`.
type graphHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// mailFacts are the typed fields of a mail read with mailFields.
func (m graphMail) mailFacts() core.SourceMailFacts {
	headers := make([]wire.Header, len(m.Headers))
	for i, header := range m.Headers {
		headers[i] = wire.Header{Name: header.Name, Value: header.Value}
	}
	facts := wire.ParseMailFacts(headers, wire.MailFactsOptions{Invitation: m.meetingType() != ""})
	if len(headers) == 0 {
		// Without headers, "no offer to unsubscribe" and "an ordinary mail" are not known.
		facts.Unsubscribe = core.MailAbsent
		if facts.Kind != core.MailKindInvitation {
			facts.Kind = core.MailAbsent
		}
	}
	if m.Importance != "" {
		facts.Importance = nativeImportance(m.Importance)
	}
	if m.ReadReceipt != nil {
		facts.ReadReceiptRequested = *m.ReadReceipt
	}
	// No verdict for now: a sender can write an Authentication-Results header, and whether Microsoft 365 puts its
	// own above it on every mail is not verified on a test tenant yet (visum#814). The fields the sender sets are
	// therefore not trusted.
	facts.DMARC = core.MailAbsent
	facts.Flagged = m.Flag.Status == flagSet
	facts.Addresses = m.roleAddresses(facts.Addresses)
	return facts
}

func nativeImportance(value string) string {
	switch strings.ToLower(value) {
	case "low":
		return core.MailImportanceLow
	case "normal":
		return core.MailImportanceNormal
	case "high":
		return core.MailImportanceHigh
	}
	return core.MailOther
}

// roleAddresses are the sender, reply-to and bcc addresses: those of the fields of Graph, those of the headers
// for a role Graph gives none. Graph names a sender on every mail: it counts when it is not the author.
func (m graphMail) roleAddresses(fromHeaders []core.SourceRecipient) []core.SourceRecipient {
	var sender []graphRecipient
	if m.Sender != nil && (m.From == nil || !strings.EqualFold(m.Sender.Address.Address, m.From.Address.Address)) {
		sender = []graphRecipient{*m.Sender}
	}
	out := []core.SourceRecipient{}
	for _, group := range []struct {
		role   string
		people []graphRecipient
	}{{core.MailRoleSender, sender}, {core.MailRoleReplyTo, m.ReplyTo}, {core.MailRoleBcc, m.Bcc}} {
		found := nativeAddresses(group.role, group.people)
		if len(found) == 0 {
			for _, person := range fromHeaders {
				if person.Role == group.role {
					found = append(found, person)
				}
			}
		}
		out = append(out, found...)
	}
	return out
}

// nativeAddresses are the people of one field, each once, as the parser gives those of a header: a lower-case
// mail address, and a name that is never a URL.
func nativeAddresses(role string, people []graphRecipient) []core.SourceRecipient {
	out, seen := []core.SourceRecipient{}, map[string]bool{}
	for _, person := range people {
		address := strings.ToLower(strings.TrimSpace(person.Address.Address))
		if !strings.Contains(address, "@") || seen[address] {
			continue
		}
		seen[address] = true
		name := strings.TrimSpace(person.Address.Name)
		if strings.Contains(name, "://") {
			name = ""
		}
		out = append(out, core.SourceRecipient{Name: name, Mail: address, Role: role})
	}
	return out
}
