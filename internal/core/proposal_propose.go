// Pure: the facts come from the caller, nothing is read or written here. Refusals run in Python's order.

package core

import (
	"strconv"
	"strings"
	"time"
)

const (
	codeUnreadAttachments = "pieces_non_lues"       //nolint:misspell // internal code shared with Python
	codeModeNeverPropose  = "mode_jamais"           //nolint:misspell // internal code shared with Python
	codeOwnerReaction     = "reaction_du_titulaire" //nolint:misspell // internal code shared with Python
)

// Attachments of a message with none stored count as one: they were never read.
func UnreadAttachmentCount(hasAttachments bool, read []bool) int {
	if !hasAttachments {
		return 0
	}
	if len(read) == 0 {
		return 1
	}
	unread := 0
	for _, done := range read {
		if !done {
			unread++
		}
	}
	return unread
}

type ProposeChecks struct {
	Unread         int
	ToList         []string
	Send           string
	ModeRuleID     *int64
	HiddenRule     bool // the deciding line is one the caller is not told about (#929)
	OwnerReactions []OwnerReaction
	Despite        bool
}

// In Python's order; all of them come back together.
func ProposeRefusals(c ProposeChecks, loc *time.Location, tr *Translator) []Refusal {
	var refusals []Refusal
	if c.Unread > 0 {
		sentence := tr.M("msg.services_envoi.unread_attachments", IntParam("n", int64(c.Unread)))
		if len(c.ToList) > 0 {
			sentence += "."
		}
		refusals = append(refusals, Refusal{Code: codeUnreadAttachments,
			Reason: strings.Join(append([]string{sentence}, c.ToList...), " "), Rule: tr.T("regle.piece_lue")})
	}
	if c.Send == SendNever {
		id := "None" // Python formats an absent rule as None
		if c.ModeRuleID != nil {
			id = strconv.FormatInt(*c.ModeRuleID, 10)
		}
		rule := tr.T("regle.regle_mode", StringParam("id", id))
		if c.HiddenRule {
			rule = tr.T("msg.services_preflight.hidden_rule")
		}
		refusals = append(refusals, Refusal{Code: codeModeNeverPropose,
			Reason: tr.T("msg.services_envoi.mode_never_propose"), Rule: rule})
	}
	if len(c.OwnerReactions) > 0 && !c.Despite {
		refusals = append(refusals, Refusal{Code: codeOwnerReaction, RuleFirst: true, // Python lists its rule first
			Rule:   tr.T("msg.services_envoi.owner_reaction_rule"),
			Reason: tr.T("msg.services_envoi.owner_already_reacted", StringParam("reactions", OwnerReactionsText(c.OwnerReactions, loc, tr)))})
	}
	return refusals
}

// "" when there is none.
func DespiteReactionWarning(reactions []OwnerReaction, loc *time.Location, tr *Translator) string {
	if len(reactions) == 0 {
		return ""
	}
	return tr.T("msg.services_envoi.proposed_despite_reaction", StringParam("reactions", OwnerReactionsText(reactions, loc, tr)))
}

func DefaultProposalOptions(tr *Translator) []string {
	return []string{
		tr.T("msg.services_envoi.option_send_as_is"),
		tr.T("msg.services_envoi.option_correct"),
		tr.T("msg.services_envoi.option_no_reply"),
	}
}

type IgnoredTopic struct {
	ID        int64
	Inherited bool
}

// An automatic mode only answers somebody still waiting.
func ProposeMessageMode(mode SendMode, channelType string, msg MessageForAuto, answeredAfter bool,
	ignored *IgnoredTopic, tr *Translator) SendMode {
	if obstacle := AutoObstacle(mode, channelType, &msg, answeredAfter, nil); obstacle != "" {
		mode = OnOwnerAgreement(mode, obstacle, &msg.ID)
	}
	if channelType == ChannelMail {
		mode = WithoutMailMark(mode)
	}
	if channelType == ChannelNotes && mode.Mark != MarkMarquee {
		mode.Mark = MarkMarquee
		mode.Explanation = append(append([]string{}, mode.Explanation...),
			tr.T("msg.services_envoi.notes_mark_imposed", StringParam("marque", DefaultMarkText)))
	}
	if ignored != nil {
		origin := "msg.services_envoi.topic_unknown_origin"
		if ignored.Inherited {
			origin = "msg.services_envoi.topic_inherited"
		}
		mode.Explanation = append(append([]string{}, mode.Explanation...),
			tr.M("msg.services_envoi.topic_ignored", IntParam("id", ignored.ID), StringParam("origine", tr.T(origin))))
	}
	return mode
}

// An automatic mode falls back to a proposal: nobody is waiting for a reply.
func ProposeFirstMessageMode(mode SendMode, channelType, names string, tr *Translator) SendMode {
	mode.Explanation = append(append([]string{}, mode.Explanation...),
		tr.T("msg.services_chat.mode_first_message", StringParam("noms", names)))
	if obstacle := AutoObstacle(mode, channelType, nil, false, nil); obstacle != "" {
		mode = OnOwnerAgreement(mode, obstacle, nil)
	}
	return mode
}

func ProposePersonModeRefusal(mode SendMode, names string, tr *Translator) []Refusal {
	if mode.Send != SendNever {
		return nil
	}
	id := "None"
	if shown := mode.ShownRuleID(); shown != nil {
		id = strconv.FormatInt(*shown, 10)
	}
	rule := tr.T("rule_label.mode_rule", StringParam("id", id))
	if mode.HiddenRule {
		rule = tr.T("msg.services_preflight.hidden_rule")
	}
	return []Refusal{{
		Code:   codeModeNeverPropose,
		Reason: tr.T("msg.services_chat.matrix_forbids", StringParam("noms", names)),
		Rule:   rule,
	}}
}
