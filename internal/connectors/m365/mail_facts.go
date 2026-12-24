// What Graph states in a field of its own wins over the headers (visum#814).

package m365

import (
	"strings"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const flagSet = "flagged"

type graphHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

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
	// No verdict yet: a sender can write an Authentication-Results header, and Microsoft's own is not verified on a test tenant (visum#814).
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
