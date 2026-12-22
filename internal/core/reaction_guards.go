// The local checks of a reaction (ported from the local-controls function and the uncertain-outcome refusal of
// `assistant/services_reaction.py`): a reaction is set in a chat of the active connector's system, of a kind a
// reaction lives in, on a message that carries a source identifier — and never while an earlier reaction on the same
// message is of uncertain outcome. Pure: what the caller read arrives in the call, the answer is the list of every
// refusal that applies, and an empty list is the only authorization.

package core

import "slices"

// ReactionChannelTypes are the channel kinds a reaction can be set in (`TYPES_CHAT`).
var ReactionChannelTypes = []string{ChannelTypeChat1a1, ChannelTypeGroupChat, ChannelNotes}

// ReactionTargetKind is the kind of target of a reaction (`type_cible`): a one-to-one chat or a notes chat is a chat,
// unless an exact-members guard makes it a group; a group chat is a group. Any other kind is "" — not reactable.
func ReactionTargetKind(channelType string, guarded bool) string {
	switch channelType {
	case ChannelTypeChat1a1, ChannelNotes:
		if guarded {
			return TargetGroup
		}
		return TargetChat
	case ChannelTypeGroupChat:
		return TargetGroup
	default:
		return ""
	}
}

// ReactionChannel is the channel and the message a reaction is about, as the local checks read them.
type ReactionChannel struct {
	ChannelSystem string // the system the channel belongs to, as stored
	ActiveSystem  string // the system of the active connector (`registre.systeme`)
	ChannelType   string
	MessageRef    string // the source identifier of the message (`ref_message`), "" when it has none
}

// LocalReactionRefusals answers the refusals proper to a reaction (the local-controls function of Python), added
// the send guardrail: a channel of another system, a kind no reaction lives in, a message without a source identifier.
func LocalReactionRefusals(rc ReactionChannel, tr *Translator) []Refusal {
	refusals := []Refusal{}
	if rc.ChannelSystem != rc.ActiveSystem {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel,
			Reason: tr.T("msg.services_reaction.no_reaction_connector", StringParam("systeme", rc.ChannelSystem)), //nolint:misspell // parameter name shared with Python
			Rule:   tr.T("rule_label.connectors")})
	}
	if !slices.Contains(ReactionChannelTypes, rc.ChannelType) {
		refusals = append(refusals, Refusal{Code: CodeUnsupportedChannel,
			Reason: tr.T("msg.services_reaction.channel_type_unsupported", StringParam("type", rc.ChannelType)),
			Rule:   tr.T("rule_label.connectors")})
	}
	if rc.MessageRef == "" {
		refusals = append(refusals, Refusal{Code: CodeReactionWithoutSourceID,
			Reason: tr.T("msg.services_reaction.no_graph_id"), Rule: tr.T("rule_label.connectors")})
	}
	return refusals
}

// UncertainReactionRefusal refuses a reaction on a message whose earlier reaction is of uncertain outcome
// (`refus_reaction_incertaine`): the earlier send is checked and resolved first.
func UncertainReactionRefusal(sendID int64, tr *Translator) Refusal {
	return Refusal{Code: CodeReactionUncertain, RuleFirst: true, Rule: tr.T("regle.envoi_unique"),
		Reason: tr.M("msg.services_reaction.uncertain_reaction_pending", IntParam("id", sendID))}
}
