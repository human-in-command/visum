// The pure rules of `proposal drop` (ported from `cmd_ranger` of `assistant/services_brouillon.py`):
// the coded settlement reason, order-preserving proposal ID deduplication, and the default target
// status for covered messages. Pure: no I/O, no clock, no database.

package core

// ReasonProposalDropped is the coded message status reason written when a draft is dropped.
const ReasonProposalDropped = "proposal_dropped"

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
