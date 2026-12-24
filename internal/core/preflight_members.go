package core

import (
	"cmp"
	"slices"
	"strings"
)

const noAddressMark = "(sans adresse)" //nolint:misspell // data token shared with Python (`membres.SANS_ADRESSE`)

func MemberLabel(p SourcePerson) string {
	if p.Mail != "" && !p.MailUncertain {
		return p.Mail
	}
	ref := cmp.Or(p.AccountID, p.MessagingID)
	var text string
	if p.Mail != "" {
		text = p.Mail + " " + unsafeAddressMark
	} else {
		text = cmp.Or(p.Name, "?") + " " + noAddressMark
	}
	if ref != "" {
		return text + " [" + ref + "]"
	}
	return text
}

func MemberLabels(members []SourcePerson) []string {
	labels := make([]string, len(members))
	for i, m := range members {
		labels[i] = MemberLabel(m)
	}
	return labels
}

func ShouldConfirmMembers(action, channelType, channelRef string, hasChannel, hasExactMembersGuard bool) bool {
	return (action == PreflightActionMessage || action == PreflightActionReaction) &&
		hasChannel && channelType == ChannelTypeGroupChat &&
		!IsNewChatRef(channelRef) && !hasExactMembersGuard
}

type GroupMembersOutcome struct {
	Confirmed   []string
	Fingerprint string
	Warning     string
}

func ConfirmGroupMembers(previousRaw, readLabels []string, tr *Translator) GroupMembersOutcome {
	confirmed := SealedMembers(readLabels)
	if len(confirmed) == 0 {
		return GroupMembersOutcome{}
	}
	outcome := GroupMembersOutcome{
		Confirmed:   confirmed,
		Fingerprint: SealMembers(confirmed),
	}
	previous := SealedMembers(previousRaw)
	if len(previous) > 0 && !slices.Equal(previous, confirmed) {
		outcome.Warning = tr.T("warn.preflight.membres_changes", StringParam("membres", strings.Join(confirmed, ", ")))
	}
	return outcome
}

// nil when the field is absent or not a list.
func ContextStringList(obj OrderedObject, key string) []string {
	value, ok := obj.Get(key)
	if !ok || value.Kind != ValueList {
		return nil
	}
	out := make([]string, 0, len(value.List))
	for _, item := range value.List {
		if item.Kind == ValueString {
			out = append(out, item.Text)
		}
	}
	return out
}

func ReactionTextError(err error, tr *Translator) error {
	return &AppError{Reason: tr.T("erreur.preflight.reaction_texte", StringParam("detail", err.Error()))}
}
