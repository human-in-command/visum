// The guardrails of `propose` for a received message or a first message to somebody (ported from `cmd_proposer`,
// `nb_pieces_non_lues` of `assistant/services_envoi.py` and `cmd_proposer`, `mode_personnes` of
// `assistant/services_chat.py`): which refusals stop a proposal, in Python's order, and the options the owner is
// offered by default. Pure: the facts come from the caller, nothing is read or written here.

package core

import (
	"strconv"
	"strings"
	"time"
)

// Internal refusal codes of `propose`, shared with Python and translated at the boundary.
const (
	codeUnreadAttachments = "pieces_non_lues"       //nolint:misspell // internal code shared with Python
	codeModeNeverPropose  = "mode_jamais"           //nolint:misspell // internal code shared with Python
	codeOwnerReaction     = "reaction_du_titulaire" //nolint:misspell // internal code shared with Python
)

// UnreadAttachmentCount is the number of attachments of a message nobody read (`nb_pieces_non_lues`). A message that
// has attachments but none stored counts for one: they were never read, so prudence says so. read holds, for each
// stored attachment, whether it was read.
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

// ProposeChecks are the facts the guardrails of `propose` read.
type ProposeChecks struct {
	Unread         int      // the unread attachments over the burst and the message
	ToList         []string // the notes saying an attachment list is missing
	Send           string   // the send mode of the message
	ModeRuleID     *int64   // the matrix rule that decided it
	HiddenRule     bool     // the deciding line is one the caller is not told about (#929)
	OwnerReactions []OwnerReaction
	Despite        bool // `--despite-reaction`
}

// ProposeRefusals are the refusals that stop a proposal, in the order Python gives them: unread attachments, a matrix
// that forbids any reply, then an owner reaction nobody asked to override. All of them come back together.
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

// DespiteReactionWarning is the warning of a proposal made over an owner reaction, "" when there is none.
func DespiteReactionWarning(reactions []OwnerReaction, loc *time.Location, tr *Translator) string {
	if len(reactions) == 0 {
		return ""
	}
	return tr.T("msg.services_envoi.proposed_despite_reaction", StringParam("reactions", OwnerReactionsText(reactions, loc, tr)))
}

// DefaultProposalOptions are the answers offered to the owner when the call names none (`OPTIONS_DEFAUT`).
func DefaultProposalOptions(tr *Translator) []string {
	return []string{
		tr.T("msg.services_envoi.option_send_as_is"),
		tr.T("msg.services_envoi.option_correct"),
		tr.T("msg.services_envoi.option_no_reply"),
	}
}

// IgnoredTopic says a topic on the message that does not drive the matrix: only a topic set explicitly does.
type IgnoredTopic struct {
	ID        int64
	Inherited bool // taken from the last message of the conversation, else of an unknown origin
}

// ProposeMessageMode is the mode of a proposal for a message (`_mode`): an automatic mode only answers somebody still
// waiting, a mail never carries the mark, the owner's notes chat always does (and says so), and a topic that does not
// drive the matrix is named in the explanation. The matrix itself is resolved by the caller.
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

// ProposeFirstMessageMode is the mode of a proposal for a first message to somebody (`mode_personnes` and
// the reply guard in `assistant/services_chat.py`): no origin message means no explicit topic engages the matrix, and an
// automatic mode falls back to a proposal because nobody is waiting for a reply.
func ProposeFirstMessageMode(mode SendMode, channelType, names string, tr *Translator) SendMode {
	mode.Explanation = append(append([]string{}, mode.Explanation...),
		tr.T("msg.services_chat.mode_first_message", StringParam("noms", names)))
	if obstacle := AutoObstacle(mode, channelType, nil, false, nil); obstacle != "" {
		mode = OnOwnerAgreement(mode, obstacle, nil)
	}
	return mode
}

// ProposePersonModeRefusal refuses a first-message proposal when the matrix forbids writing to these recipients.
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
