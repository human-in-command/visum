// Refused the same way whether it names an account outside the reach or none, so a key cannot guess the accounts it does not hold.

package core

// Options that name nothing designate them all.
func ReachFilterMatches(accounts []Compte, spacesBySlug map[string]Espace, filter AccountFilter,
	slugs map[string]bool) bool {
	if filter == (AccountFilter{}) {
		return true
	}
	held := []Compte{}
	for _, account := range accounts {
		if slugs[account.Slug] {
			held = append(held, account)
		}
	}
	return len(FilterAccounts(held, spacesBySlug, filter, false)) > 0
}
