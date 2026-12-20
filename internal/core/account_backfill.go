// Pure account-backfill rules (ported from `assistant/noyau/comptes.py`, visum#135): what
// `collection backfill-accounts` corrects. The channel is the authority: a message, a send or an
// event comes from the system and the account of its channel. An account already noted is never
// replaced; an account that is not certain stays empty. No database, no clock, no I/O.
package core

// BackfillAccount is one `compte` row the plan reads: its id, provider and space.
type BackfillAccount struct {
	ID       int64
	Provider string
	EspaceID *int64
}

// BackfillChannel is one `canal` row the plan reads.
type BackfillChannel struct {
	ID         int64
	System     string
	RefExterne string
	CompteID   *int64
	EspaceID   *int64
}

// BackfillLine is one `evenement` or `envoi` row the plan reads.
type BackfillLine struct {
	ID       int64
	CanalID  int64
	CompteID *int64
	EspaceID *int64
}

// BackfillLink is one `lien` row the plan reads, carrying the channel of its object.
type BackfillLink struct {
	ID         int64
	ObjetTable string
	ObjetID    int64
	Type       string
	Valeur     string
	System     string
	CanalID    int64
}

// BackfillWrite is one row correction: the account to set, and the space (the row keeps its own
// when it already has one).
type BackfillWrite struct {
	ID       int64
	CompteID int64
	EspaceID *int64
}

// BackfillLinkWrite is one link correction: the system to set, or nil when the right link already
// exists and this one must simply be dropped.
type BackfillLinkWrite struct {
	ID     int64
	System *string
}

// BackfillPlan is what `collection backfill-accounts` must correct (`plan_reprise`).
type BackfillPlan struct {
	Channels []BackfillWrite
	Events   []BackfillWrite
	Sends    []BackfillWrite
	Links    []BackfillLinkWrite
	// WithoutAccount counts, per table, the rows that stay without an account.
	WithoutAccount map[string]int64
}

// backfillLinksTable is the (object table, link type) pairs the collection and the sends pose
// themselves; the others are added by hand and never touched.
var backfillLinksTable = map[[2]string]bool{
	{"message", "message_id"}: true,
	{"envoi", "message"}:      true,
}

// channelKey is one (system, account, external ref) triple a channel row claims. The account is a
// value, not a pointer: two distinct pointers of the same id must key the same claim.
type channelKey struct {
	System   string
	CompteID int64
	HasOne   bool
	Ref      string
}

// claimOf is the key of one channel row.
func claimOf(c BackfillChannel) channelKey {
	key := channelKey{System: c.System, Ref: c.RefExterne}
	if c.CompteID != nil {
		key.CompteID, key.HasOne = *c.CompteID, true
	}
	return key
}

// certainAccounts maps channel id -> account for the channels without an account whose system has
// exactly one account (`comptes_certains`).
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
			// a claimed account is another one when it is set and not the single account's id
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

// completeLines plans the rows without an account whose channel has one (the pure
// completion helper of `noyau/comptes.py`): each entry keeps the input order. accountOf maps
// channel id -> (account, space) of the channel.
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

// PlanAccountBackfill builds the whole correction plan (`plan_reprise`).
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

// countWithout counts the rows that stay without an account: those without one, minus the fixed.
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

// planLinks plans the link corrections (`plan_reprise`, links part): a link whose system differs
// from its channel's moves to the channel's system, unless the right link already exists — then it
// is a duplicate and must be dropped. Collection- and send-posed link types only.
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

// derefInt answers the value of a nullable int, 0 when nil.
func derefInt(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
