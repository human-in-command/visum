// Never replace a noted account; leave an uncertain one empty (visum#135).
package core

type BackfillAccount struct {
	ID       int64
	Provider string
	EspaceID *int64
}

type BackfillChannel struct {
	ID         int64
	System     string
	RefExterne string
	CompteID   *int64
	EspaceID   *int64
}

type BackfillLine struct {
	ID       int64
	CanalID  int64
	CompteID *int64
	EspaceID *int64
}

type BackfillLink struct {
	ID         int64
	ObjetTable string
	ObjetID    int64
	Type       string
	Valeur     string
	System     string
	CanalID    int64
}

type BackfillWrite struct {
	ID       int64
	CompteID int64
	EspaceID *int64
}

// Nil system: the right link already exists, so this one is a duplicate to drop.
type BackfillLinkWrite struct {
	ID     int64
	System *string
}

type BackfillPlan struct {
	Channels       []BackfillWrite
	Events         []BackfillWrite
	Sends          []BackfillWrite
	Links          []BackfillLinkWrite
	WithoutAccount map[string]int64
}

// Link types the collection and the sends set themselves; manual ones are never touched.
var backfillLinksTable = map[[2]string]bool{
	{"message", "message_id"}: true,
	{"envoi", "message"}:      true,
}

// The account is a value, not a pointer: two pointers to one id must key the same claim.
type channelKey struct {
	System   string
	CompteID int64
	HasOne   bool
	Ref      string
}

func claimOf(c BackfillChannel) channelKey {
	key := channelKey{System: c.System, Ref: c.RefExterne}
	if c.CompteID != nil {
		key.CompteID, key.HasOne = *c.CompteID, true
	}
	return key
}

func certainAccounts(accounts []BackfillAccount, channels []BackfillChannel) map[int64]BackfillAccount {
	taken := make(map[channelKey]bool, len(channels))
	for _, c := range channels {
		taken[claimOf(c)] = true
	}
	byProvider := map[string][]BackfillAccount{}
	for _, a := range accounts {
		byProvider[a.Provider] = append(byProvider[a.Provider], a)
	}
	found := map[int64]BackfillAccount{}
	for _, c := range channels {
		if c.CompteID != nil {
			continue
		}
		candidates := byProvider[c.System]
		if len(candidates) != 1 {
			continue
		}
		only := candidates[0]
		others := false
		for key := range taken {
			if key.System == c.System && key.HasOne && key.CompteID != only.ID {
				others = true
				break
			}
		}
		if !others && !taken[channelKey{System: c.System, CompteID: only.ID, HasOne: true, Ref: c.RefExterne}] {
			found[c.ID] = only
		}
	}
	return found
}

func completeLines(lines []BackfillLine, accountOf map[int64]BackfillWrite) []BackfillWrite {
	plan := []BackfillWrite{}
	for _, line := range lines {
		from := accountOf[line.CanalID]
		if line.CompteID == nil && from.CompteID != 0 {
			space := from.EspaceID
			if line.EspaceID != nil {
				space = line.EspaceID
			}
			plan = append(plan, BackfillWrite{ID: line.ID, CompteID: from.CompteID, EspaceID: space})
		}
	}
	return plan
}

func PlanAccountBackfill(accounts []BackfillAccount, channels []BackfillChannel,
	events, sends []BackfillLine, links []BackfillLink) BackfillPlan {
	certain := certainAccounts(accounts, channels)
	certainByChannel := map[int64]BackfillWrite{}
	for id, account := range certain {
		certainByChannel[id] = BackfillWrite{ID: id, CompteID: account.ID, EspaceID: account.EspaceID}
	}
	channelLines := make([]BackfillLine, len(channels))
	for i, c := range channels {
		channelLines[i] = BackfillLine{ID: c.ID, CanalID: c.ID, CompteID: c.CompteID, EspaceID: c.EspaceID}
	}
	planChannels := completeLines(channelLines, certainByChannel)
	fixed := map[int64]BackfillWrite{}
	for _, w := range planChannels {
		fixed[w.ID] = w
	}
	accountOf := make(map[int64]BackfillWrite, len(channels))
	for _, c := range channels {
		account, espace := c.CompteID, c.EspaceID
		if w, ok := fixed[c.ID]; ok {
			account, espace = &w.CompteID, w.EspaceID
		}
		accountOf[c.ID] = BackfillWrite{CompteID: derefInt(account), EspaceID: espace}
	}
	plan := BackfillPlan{
		Channels:       planChannels,
		Events:         completeLines(events, accountOf),
		Sends:          completeLines(sends, accountOf),
		WithoutAccount: map[string]int64{},
	}
	plan.WithoutAccount["canaux"] = countWithout(channels, len(plan.Channels))
	plan.WithoutAccount["evenements"] = countWithout(events, len(plan.Events))
	plan.WithoutAccount["envois"] = countWithout(sends, len(plan.Sends))
	plan.Links = planLinks(links, channels)
	return plan
}

func countWithout[T interface{ withoutAccount() bool }](rows []T, fixed int) int64 {
	var n int64
	for _, row := range rows {
		if row.withoutAccount() {
			n++
		}
	}
	return n - int64(fixed)
}

func (c BackfillChannel) withoutAccount() bool { return c.CompteID == nil }
func (l BackfillLine) withoutAccount() bool    { return l.CompteID == nil }

func planLinks(links []BackfillLink, channels []BackfillChannel) []BackfillLinkWrite {
	systemOf := make(map[int64]string, len(channels))
	knownSystems := map[string]bool{}
	for _, c := range channels {
		systemOf[c.ID] = c.System
		knownSystems[c.System] = true
	}
	type linkKey struct {
		table  string
		objet  int64
		system string
		kind   string
		valeur string
	}
	known := map[linkKey]bool{}
	for _, l := range links {
		known[linkKey{l.ObjetTable, l.ObjetID, l.System, l.Type, l.Valeur}] = true
	}
	plan := []BackfillLinkWrite{}
	for _, l := range links {
		right, hasChannel := systemOf[l.CanalID]
		if !hasChannel || l.System == right || !knownSystems[l.System] ||
			!backfillLinksTable[[2]string{l.ObjetTable, l.Type}] {
			continue
		}
		key := linkKey{l.ObjetTable, l.ObjetID, right, l.Type, l.Valeur}
		if known[key] {
			plan = append(plan, BackfillLinkWrite{ID: l.ID, System: nil})
		} else {
			system := right
			plan = append(plan, BackfillLinkWrite{ID: l.ID, System: &system})
		}
		known[key] = true
	}
	return plan
}

// Nil reads as 0.
func derefInt(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
