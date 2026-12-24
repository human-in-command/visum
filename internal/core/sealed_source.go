// The filter of the sealed persons on mails read at the source. Pure.

package core

import "strings"

func sealedSourceKey(address string) string { return strings.ToLower(strings.TrimSpace(address)) }

// sourceMailPeople are the addresses of one mail: its author, its recipients and every typed address.
func sourceMailPeople(m SourceMessage) []string {
	out := []string{}
	add := func(address string) {
		if sealedSourceKey(address) != "" {
			out = append(out, address)
		}
	}
	add(m.Author.Mail)
	for _, r := range m.Recipients {
		add(r.Mail)
	}
	if m.MailFacts != nil {
		for _, r := range m.MailFacts.Addresses {
			add(r.Mail)
		}
	}
	return out
}

// SourceMailAddresses are the addresses of these mails, for the lookup of the sealed persons among them.
func SourceMailAddresses(mails []SourceMessage) []string {
	out := []string{}
	for _, m := range mails {
		out = append(out, sourceMailPeople(m)...)
	}
	return out
}

// addressedMail says a typed address is one a mail is sent to, the roles the stored reads count.
func addressedMail(role string) bool { return role == "to" || role == "cc" || role == MailRoleBcc }

// sealedSourceMail is the rule of the stored reads on one mail: its author is sealed, or everyone else than the
// owner who writes or receives it is, at least one.
func sealedSourceMail(m SourceMessage, closed, owner map[string]bool) bool {
	others := []string{}
	if !m.FromOwner {
		if closed[sealedSourceKey(m.Author.Mail)] {
			return true
		}
		others = append(others, m.Author.Mail)
	}
	recipients := m.Recipients
	if m.MailFacts != nil {
		recipients = append(append([]SourceRecipient{}, recipients...), m.MailFacts.Addresses...)
	}
	for _, r := range recipients {
		if addressedMail(r.Role) {
			others = append(others, r.Mail)
		}
	}
	sealed := false
	for _, address := range others {
		switch key := sealedSourceKey(address); {
		case owner[key]:
		case closed[key]:
			sealed = true
		default:
			return false
		}
	}
	return sealed
}

// LeaveOutSealedMails keeps the mails the sealed persons do not close (sealedSourceMail) and no sealed stored message
// stands for (by its reference).
func LeaveOutSealedMails(mails []SourceMessage, sealed, owner []string, sealedRefs map[string]bool) []SourceMessage {
	closed, own := map[string]bool{}, map[string]bool{}
	for _, address := range sealed {
		closed[sealedSourceKey(address)] = true
	}
	for _, address := range owner {
		own[sealedSourceKey(address)] = true
	}
	kept := []SourceMessage{}
	for _, m := range mails {
		if !sealedRefs[m.Ref] && !sealedSourceMail(m, closed, own) {
			kept = append(kept, m)
		}
	}
	return kept
}
