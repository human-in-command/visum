// The account options of a command under a client key's reach. An option that designates no account of the reach is
// refused the same way whether it names something outside the reach or nothing at all, so that a key cannot guess the
// spaces and accounts it does not hold. Pure.

package core

// ReachFilterMatches says the options of a command designate at least one account among slugs, those of the reach;
// options that name nothing designate them all.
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
