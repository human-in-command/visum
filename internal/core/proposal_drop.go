// The pure rules of `proposal drop` (ported from `cmd_ranger` of `assistant/services_brouillon.py`):
// the coded settlement reason, order-preserving proposal ID deduplication, and the default target
// status for covered messages. Pure: no I/O, no clock, no database.

package core

import (
	"regexp"
	"strconv"
)

// ReasonProposalDropped is the coded message status reason written when a draft is dropped.
const ReasonProposalDropped = "proposal_dropped"

// droppedWordsPattern reads `proposal_dropped #N: words` back. The words may hold anything, other codes included:
// every reader of a coded reason matches the start of the reason, or all of it.
var droppedWordsPattern = regexp.MustCompile(`(?s)^` + ReasonProposalDropped + ` #(\d+): .`)

// Reason is the reason a settled message carries: the code, the proposal id, then the words when there are some.
func (s Settlement) Reason(proposalID int64) string {
	coded := SettlementReason(s.Code, proposalID)
	if s.Words == "" {
		return coded
	}
	return coded + ": " + s.Words
}

// DroppedReasonWords tells a dropped draft reason that holds words: the proposal they are about, and the reason
// without them, for a caller who may not read that proposal. False for any other reason.
func DroppedReasonWords(reason string) (proposalID int64, coded string, ok bool) {
	groups := droppedWordsPattern.FindStringSubmatch(reason)
	if groups == nil {
		return 0, "", false
	}
	proposalID, err := strconv.ParseInt(groups[1], 10, 64)
	if err != nil {
		return 0, "", false
	}
	return proposalID, SettlementReason(ReasonProposalDropped, proposalID), true
}

// DedupeProposalIDs drops repeated proposal IDs while preserving first-seen input order.
func DedupeProposalIDs(ids []int64) []int64 {
	return dedupeInt64s(ids)
}

// ResolveDropMessageStatus returns the target status for messages covered by a dropped proposal,
// defaulting to `to_reply` (`a_repondre`) when the flag is omitted.
func ResolveDropMessageStatus(choice string) string {
	if choice == "" {
		return MessageStatusToReply
	}
	return choice
}
