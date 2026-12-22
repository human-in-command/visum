// The reach of a client key on the checkpoint schedules (#799), which live in the configuration and not in the
// database: the store cannot cut them. Pure.

package core

// ScopesInReach keeps the checkpoint schedules a reach may see: the default one, and those of the spaces and accounts
// it holds, by slug. Pure.
func ScopesInReach(scopes []ScheduleScope, spaces, accounts map[string]bool) []ScheduleScope {
	out := []ScheduleScope{}
	for _, scope := range scopes {
		switch scope.Kind {
		case ScheduleScopeSpace:
			if !spaces[scope.Slug] {
				continue
			}
		case ScheduleScopeAccount:
			if !accounts[scope.Slug] {
				continue
			}
		}
		out = append(out, scope)
	}
	return out
}
