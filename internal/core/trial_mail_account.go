package core

func TrialMailAccount(spaces SpaceAccounts, demoProvider string) *Compte {
	bySlug := map[string]Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	active := FilterAccounts(spaces.Accounts, bySlug, AccountFilter{}, true)
	if len(active) == 0 || active[0].Provider != demoProvider {
		return nil
	}
	return &active[0]
}
