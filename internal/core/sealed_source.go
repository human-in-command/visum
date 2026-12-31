package core

import "strings"

func sealedSourceKey(address string) string { return strings.ToLower(strings.TrimSpace(address)) }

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

func SourceMailAddresses(mails []SourceMessage) []string {
	out := []string{}
	for _, m := range mails {
		out = append(out, sourceMailPeople(m)...)
	}
	return out
}

func addressedMail(role string) bool { return role == "to" || role == "cc" || role == MailRoleBcc }

// A mail is closed when its author is sealed, or when every other person on it than the owner is, at least one.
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

func LeaveOutSealedRecipients(recipients []SourceRecipient, addresses, names []string) []SourceRecipient {
	closed, named := map[string]bool{}, map[string]bool{}
	for _, address := range addresses {
		closed[sealedSourceKey(address)] = true
	}
	for _, name := range names {
		named[SealedNameKey(name)] = true
	}
	delete(closed, "")
	delete(named, "")
	kept := make([]SourceRecipient, 0, len(recipients))
	for _, r := range recipients {
		unaddressed := !strings.Contains(r.Mail, "@")
		if closed[sealedSourceKey(r.Mail)] ||
			(unaddressed && (closed[sealedSourceKey(r.Name)] || named[SealedNameKey(r.Name)])) {
			continue
		}
		kept = append(kept, r)
	}
	return kept
}
