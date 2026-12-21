// The creation of a conversation by its first message (ported from `_correspondance`, the member part of
// `rattacher_chat_cree` and the failures of `envoyer` in `assistant/services_chat.py`): which person each member read
// again after the creation is, and what a write that opened a conversation without a message, or whose outcome is
// unknown, answers. Pure.

//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// ChatCorrespondence ties a recipient of a new conversation to the account and the address it was invited by.
type ChatCorrespondence struct {
	PersonID  int64
	AccountID string
	Mail      string
}

// Correspondence ties each person to the target they were invited by, in order (`_correspondance`): the address is
// the target's, or its user when the target was found by mail.
func Correspondence(targets []ChatTarget, personIDs []int64) []ChatCorrespondence {
	out := make([]ChatCorrespondence, len(personIDs))
	for i, id := range personIDs {
		out[i] = ChatCorrespondence{PersonID: id}
		if i >= len(targets) {
			continue
		}
		t := targets[i]
		out[i].AccountID, out[i].Mail = t.AccountID, t.Mail
		if out[i].Mail == "" && t.By == "mail" {
			out[i].Mail = t.User
		}
	}
	return out
}

// CreatedMember is one member of a created conversation to record: its person when known.
type CreatedMember struct {
	PersonID   *int64
	Mail       string
	Name       string
	AccountRef string
}

// CreatedMembersInput is what the members of a created conversation are recognized by: the owner as the source names
// them (Owner, their phones normalized), the owner's record, the recipients, the members already recorded (addresses
// lower-cased, account references), and the normalization of a phone ("" when it is not one).
type CreatedMembersInput struct {
	Members        []SourcePerson
	Owner          SourceAccount
	OwnerID        *int64
	Correspondence []ChatCorrespondence
	KnownMails     map[string]bool
	KnownRefs      map[string]bool
	Phone          func(string) string
}

// CreatedChatMembers are the members of a created conversation to record (`rattacher_chat_cree`): each one not
// recorded yet, tied to the owner when it is them, to the one recipient of a conversation of two, or else to the
// recipient whose account or certain address it has.
func CreatedChatMembers(in CreatedMembersInput) []CreatedMember {
	isOwner := ownerMatcher(in)
	out := []CreatedMember{}
	for _, m := range in.Members {
		mail := strings.ToLower(m.Mail)
		ref := m.AccountID
		if ref == "" {
			ref = m.MessagingID
		}
		if (mail != "" && in.KnownMails[mail]) || (ref != "" && in.KnownRefs[ref]) {
			continue
		}
		member := CreatedMember{Mail: m.Mail, Name: m.Name, AccountRef: ref}
		if isOwner(m) {
			member.PersonID = in.OwnerID
		} else {
			member.PersonID = recipientOf(m, in.Correspondence)
		}
		out = append(out, member)
	}
	return out
}

// ownerMatcher says whether a member is the owner: the same account, one of their addresses or of their phones.
func ownerMatcher(in CreatedMembersInput) func(SourcePerson) bool {
	phones := map[string]bool{}
	if in.Phone != nil {
		for _, phone := range in.Owner.Phones {
			if normalized := in.Phone(phone); normalized != "" {
				phones[normalized] = true
			}
		}
	}
	mails := make([]string, len(in.Owner.Addresses))
	for i, address := range in.Owner.Addresses {
		mails[i] = strings.ToLower(address)
	}
	return func(m SourcePerson) bool {
		mail, phone := strings.ToLower(m.Mail), ""
		if m.Phone != "" && in.Phone != nil {
			phone = in.Phone(m.Phone)
		}
		return (in.Owner.AccountID != "" && m.AccountID == in.Owner.AccountID) ||
			(mail != "" && slices.Contains(mails, mail)) || (phone != "" && phones[phone])
	}
}

// recipientOf is the person a member other than the owner is: the one recipient of a conversation of two, or the
// recipient whose account or certain address it has; nil when none.
func recipientOf(m SourcePerson, correspondence []ChatCorrespondence) *int64 {
	if len(correspondence) == 1 {
		id := correspondence[0].PersonID
		return &id
	}
	for _, c := range correspondence {
		if memberIs(m, c) {
			id := c.PersonID
			return &id
		}
	}
	return nil
}

// memberIs says whether a member is the recipient (`_est`): the same account, or the same certain address.
func memberIs(m SourcePerson, c ChatCorrespondence) bool {
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	if c.AccountID != "" && norm(m.AccountID) == norm(c.AccountID) {
		return true
	}
	return !m.MailUncertain && m.Mail != "" && c.Mail != "" && norm(m.Mail) == norm(c.Mail)
}

// GroupLeftWithoutMessage is what a group opened without a message adds to the failure: it is kept, and the next
// attempt posts there.
func GroupLeftWithoutMessage(chatRef string, channelID int64, tr *Translator) string {
	return tr.T("msg.services_chat.group_created_without_message", StringParam("chat", chatRef),
		IntParam("canal", channelID))
}

// CreatedMembersRefusal is the refusal of a conversation whose members, read again after its creation, are not the
// ones expected: nothing was posted. suffix is what a group opened without a message adds.
func CreatedMembersRefusal(failure *ConnectorError, suffix string, tr *Translator) error {
	gaps := make([]Value, len(failure.Gaps))
	for i, gap := range failure.Gaps {
		gaps[i] = StringValue(gap)
	}
	return NewRefusals(Refusal{Code: CodeUnexpectedMember, Reason: failure.Reason + suffix,
		Rule: tr.T("msg.services_chat.rule_members_reread"), Details: []Field{
			{Key: "chat", Value: optNonEmptyString(failure.Leftover.ChatRef)},
			{Key: "ecarts", Value: ListValue(gaps)}}})
}

// UncertainGroupCreation is what a first message answers when the creation of its group has an unknown outcome: a
// group may exist, and a new attempt would create a second one.
func UncertainGroupCreation(sendID int64, names string, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.M("msg.services_chat.uncertain_group_creation",
		StringParam("noms", names), IntParam("envoi", sendID), StringParam("erreur", pythonFailureKind(cause)),
		StringParam("detail", detail))}
}
