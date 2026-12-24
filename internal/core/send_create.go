//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

type ChatCorrespondence struct {
	PersonID  int64
	AccountID string
	Mail      string
}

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

// PersonID is nil when the person is not known.
type CreatedMember struct {
	PersonID   *int64
	Mail       string
	Name       string
	AccountRef string
}

// Phone normalizes a number; "" when it is not one.
type CreatedMembersInput struct {
	Members        []SourcePerson
	Owner          SourceAccount
	OwnerID        *int64
	Correspondence []ChatCorrespondence
	KnownMails     map[string]bool
	KnownRefs      map[string]bool
	Phone          func(string) string
}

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

// nil when there is none.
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

func memberIs(m SourcePerson, c ChatCorrespondence) bool {
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	if c.AccountID != "" && norm(m.AccountID) == norm(c.AccountID) {
		return true
	}
	return !m.MailUncertain && m.Mail != "" && c.Mail != "" && norm(m.Mail) == norm(c.Mail)
}

// The group is kept: the next attempt posts there and must not create another.
func GroupLeftWithoutMessage(chatRef string, channelID int64, tr *Translator) string {
	return tr.T("msg.services_chat.group_created_without_message", StringParam("chat", chatRef),
		IntParam("canal", channelID))
}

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

// A group may exist: a new attempt would create a second one.
func UncertainGroupCreation(sendID int64, names string, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > sendUncertainDetailRunes {
		detail = string([]rune(detail)[:sendUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.M("msg.services_chat.uncertain_group_creation",
		StringParam("noms", names), IntParam("envoi", sendID), StringParam("erreur", pythonFailureKind(cause)),
		StringParam("detail", detail))}
}
