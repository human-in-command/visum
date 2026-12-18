// The pure group rules (ported from `assistant/services_groupe.py`): which memberships really
// change, and when a change needs the owner's approval. Pure: ids in, ids out, no database.

package core

// GroupChanges answers the people whose membership really changes, each once (`a_changer`): the
// ones to add, or to take out — a membership that already matches the intent is not a change.
// `members` holds the current member ids; `requested` the ids the call names, repeats ignored.
func GroupChanges(members map[int64]bool, requested []int64, remove bool) []int64 {
	changes := []int64{}
	seen := map[int64]bool{}
	for _, id := range requested {
		if seen[id] {
			continue
		}
		seen[id] = true
		if members[id] == remove {
			changes = append(changes, id)
		}
	}
	return changes
}

// GroupNeedsApproval says whether a change needs the owner's approval (`exige_parole`): only a
// real one, in a group a mode or a mandate uses.
func GroupNeedsApproval(changes, usages int) bool {
	return changes > 0 && usages > 0
}
