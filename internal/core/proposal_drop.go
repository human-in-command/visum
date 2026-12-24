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

var droppedReasonPattern = regexp.MustCompile(`^` + ReasonProposalDropped + ` #(\d+)$`)

// DroppedProposalID is the proposal of a status reason that is exactly `proposal_dropped #N`, false for any other.
func DroppedProposalID(reason string) (int64, bool) {
	groups := droppedReasonPattern.FindStringSubmatch(reason)
	if groups == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(groups[1], 10, 64)
	return id, err == nil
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
