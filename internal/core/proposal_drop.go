// Pure: no I/O, no clock, no database.

package core

import (
	"regexp"
	"strconv"
)

const ReasonProposalDropped = "proposal_dropped"

var droppedReasonPattern = regexp.MustCompile(`^` + ReasonProposalDropped + ` #(\d+)$`)

func DroppedProposalID(reason string) (int64, bool) {
	groups := droppedReasonPattern.FindStringSubmatch(reason)
	if groups == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(groups[1], 10, 64)
	return id, err == nil
}

func ProposalDroppable(state, action, answer string) bool {
	return ProposalDecidable(state, action) || DecidedYes(state, action, answer)
}

func DecidedYes(state, action, answer string) bool {
	return state == ProposalStateDecided && action == proposalActionPropose &&
		(answer == AnswerValidatedAsIs || answer == AnswerCorrected)
}

func DedupeProposalIDs(ids []int64) []int64 {
	return dedupeInt64s(ids)
}

// Defaults to to_reply when the flag is omitted.
func ResolveDropMessageStatus(choice string) string {
	if choice == "" {
		return MessageStatusToReply
	}
	return choice
}
