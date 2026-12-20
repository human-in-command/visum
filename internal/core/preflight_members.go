// Group-member confirmation and reaction text helpers for `preflight confirm` (ported from `membres_a_confirmer`,
// `membres_vus_depuis_connecteur`, `membres.etiquette` and `cmd_confirmer` in `assistant/services_preflight.py`).
// Pure: the stored channel/context facts and re-read members in, the normalized members, seal, and warnings out.

package core

import (
	"cmp"
	"slices"
	"strings"
)

const noAddressMark = "(sans adresse)" //nolint:misspell // data token shared with Python (`membres.SANS_ADRESSE`)

// MemberLabel formats a re-read chat member as `membres.etiquette` does: their address when safe, else address or name
// with its marker and the account or messaging id.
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

// MemberLabels formats all re-read chat members (`membres_vus_depuis_connecteur`).
func MemberLabels(members []SourcePerson) []string {
	labels := make([]string, len(members))
	for i, m := range members {
		labels[i] = MemberLabel(m)
	}
	return labels
}

// ShouldConfirmMembers reports whether confirming `action` on this channel re-reads and seals group members
// (`membres_a_confirmer`): message or reaction on an existing group chat without an exact-members guard.
func ShouldConfirmMembers(action, channelType, channelRef string, hasChannel, hasExactMembersGuard bool) bool {
	return (action == PreflightActionMessage || action == PreflightActionReaction) &&
		hasChannel && channelType == ChannelTypeGroupChat &&
		!IsNewChatRef(channelRef) && !hasExactMembersGuard
}

// GroupMembersOutcome is the normalized member list, its SHA-256 seal, and an optional membership-change warning.
type GroupMembersOutcome struct {
	Confirmed   []string
	Fingerprint string
	Warning     string
}

// ConfirmGroupMembers normalizes and seals the re-read members of a group chat, warning when they differ from the
// members previously stored on the pre-flight (`cmd_confirmer`).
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

// ContextStringList extracts a list of strings from a stored context field, returning nil when absent or not a list.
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

// ReactionTextError wraps a reaction validation error (`valider_reaction` ValueError) as `cmd_confirmer` reports it.
func ReactionTextError(err error, tr *Translator) error {
	return &AppError{Reason: tr.T("erreur.preflight.reaction_texte", StringParam("detail", err.Error()))}
}
