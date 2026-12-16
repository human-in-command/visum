// Who is in a conversation that was just created (ported from `ecart_membres` and `ecart_membres_groupe` of
// `assistant/noyau/chat.py`): the members read again must be exactly the owner and the people it was opened for, each
// once, before anything is posted. Pure: the members in, the gaps out, and no gap is the only way through.

package core

import (
	"slices"
	"strings"
)

// ChatMember is a member as the source gives it again. MailCertain says the source guarantees the address: one it does
// not guarantee recognizes nobody.
type ChatMember struct {
	Name        string
	AccountID   string
	MessagingID string
	Mail        string
	MailCertain bool
}

// label is how a member is written in a refusal (`membres.etiquette`): their address when it is safe, else the address,
// its mark and the account.
func (m ChatMember) label() string {
	if m.Mail == "" {
		for _, text := range []string{m.Name, m.AccountID} {
			if text != "" {
				return text
			}
		}
		return "?"
	}
	if m.MailCertain {
		return m.Mail
	}
	text := m.Mail + " " + unsafeAddressMark
	for _, ref := range []string{m.AccountID, m.MessagingID} {
		if ref != "" {
			return text + " [" + ref + "]"
		}
	}
	return text
}

// ChatPerson is somebody expected in a conversation: the owner, or a recipient.
type ChatPerson struct {
	Name      string
	AccountID string
	Mails     []string
}

// ExpectedPerson is the person a target was opened for, as they are looked for among the members.
func (t ChatTarget) ExpectedPerson() ChatPerson {
	person := ChatPerson{Name: t.Name, AccountID: t.AccountID, Mails: []string{t.Mail}}
	if t.By == identityMail && t.Mail == "" {
		person.Mails = []string{t.User}
	}
	for _, name := range []string{t.User, "?"} {
		if person.Name == "" {
			person.Name = name
		}
	}
	return person
}

// is reports whether a member is an expected person: by account id, else by an address the source guarantees.
func (m ChatMember) is(person ChatPerson) bool {
	if account := foldKey(person.AccountID); account != "" && account == foldKey(m.AccountID) {
		return true
	}
	mail := foldKey(m.Mail)
	return m.MailCertain && mail != "" && slices.ContainsFunc(person.Mails, func(p string) bool { return foldKey(p) == mail })
}

// strangers is the gap of the members nobody expected, none when there is none.
func strangers(members []ChatMember, expected []ChatPerson, tr *Translator) []string {
	labels := []string{}
	for _, member := range members {
		if !slices.ContainsFunc(expected, member.is) {
			labels = append(labels, member.label())
		}
	}
	if len(labels) == 0 {
		return nil
	}
	return []string{tr.T("msg.chat.unexpected_members", StringParam("membres", strings.Join(labels, ", ")))}
}

// PairMemberGaps is how the members read again differ from the owner and one person (`ecart_membres`).
func PairMemberGaps(members []ChatMember, owner, person ChatPerson, tr *Translator) []string {
	gaps := []string{}
	if len(members) != 2 {
		gaps = append(gaps, tr.T("msg.chat.member_count_pair", IntParam("n", int64(len(members)))))
	}
	if !slices.ContainsFunc(members, func(m ChatMember) bool { return m.is(owner) }) {
		gaps = append(gaps, tr.T("msg.chat.owner_not_member"))
	}
	// One member cannot stand for both: the person must be there besides the owner.
	if !slices.ContainsFunc(members, func(m ChatMember) bool { return m.is(person) && !m.is(owner) }) {
		gaps = append(gaps, tr.T("msg.chat.person_absent"))
	}
	return append(gaps, strangers(members, []ChatPerson{owner, person}, tr)...)
}

// GroupMemberGaps is how the members read again differ from the owner and each recipient (`ecart_membres_groupe`):
// nobody else, each one once. A group for fewer than two recipients is not the one that was asked for.
func GroupMemberGaps(members []ChatMember, owner ChatPerson, recipients []ChatPerson, tr *Translator) []string {
	gaps := []string{}
	if len(recipients) < 2 {
		gaps = append(gaps, tr.T("msg.chat.group_needs_two"))
	}
	expected := append([]ChatPerson{owner}, recipients...)
	if len(members) != len(expected) {
		gaps = append(gaps, tr.T("msg.chat.member_count_group", IntParam("n", int64(len(members))),
			IntParam("attendus", int64(len(expected))), IntParam("destinataires", int64(len(recipients)))))
	}
	for i, person := range expected {
		name := person.Name
		if i == 0 {
			name = tr.T("msg.chat.the_owner")
		}
		found := 0
		for _, member := range members {
			if member.is(person) {
				found++
			}
		}
		switch {
		case found == 0 && i == 0:
			gaps = append(gaps, tr.T("msg.chat.owner_not_member"))
		case found == 0:
			gaps = append(gaps, tr.T("msg.chat.member_absent", StringParam("nom", name)))
		case found > 1:
			gaps = append(gaps, tr.T("msg.chat.member_repeated", StringParam("nom", name), IntParam("n", int64(found))))
		}
	}
	return append(gaps, strangers(members, expected, tr)...)
}
