// Local checks of a reaction: only in a chat of the active connector's system, of a kind reactions live in,
// on a message with a source identifier, and never while an earlier reaction on it is uncertain. Pure: an empty list is the only authorization.

package core

import "slices"

var ReactionChannelTypes = []string{ChannelTypeChat1a1, ChannelTypeGroupChat, ChannelNotes}

// An exact-members guard makes a chat a group. Any other kind is "": not reactable.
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

type ReactionChannel struct {
	ChannelSystem string
	ActiveSystem  string
	ChannelType   string
	MessageRef    string // the source identifier of the message (`ref_message`), "" when it has none
}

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

func UncertainReactionRefusal(sendID int64, tr *Translator) Refusal {
	return Refusal{Code: CodeReactionUncertain, RuleFirst: true, Rule: tr.T("regle.envoi_unique"),
		Reason: tr.M("msg.services_reaction.uncertain_reaction_pending", IntParam("id", sendID))}
}
