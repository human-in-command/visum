// Pure: ids in, ids out, no database.

package core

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

// Only a real change, in a group a mode or a mandate uses, needs the owner's approval.
func GroupNeedsApproval(changes, usages int) bool {
	return changes > 0 && usages > 0
}
