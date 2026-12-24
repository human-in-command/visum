// Reach on the checkpoint schedules (#799): they live in the configuration, so the store cannot cut them.

package core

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
