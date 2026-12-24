// Client key reach (#721). Deny by default: a key with a reach runs only the leaves marked reach-aware in cmd/visum,
// the reads cut to it, or the writes opened one by one (write_reach.go); any other leaf is refused as outside_reach.
// A key with no reach entry is unrestricted. Pure: the rows arrive with the call.

package core

import (
	"sort"
	"strconv"
	"strings"
)

const CodeOutsideReach = "outside_reach"

type ReachEntry struct {
	SpaceID   int64 // 0 when the row names an account
	AccountID int64 // 0 when the row names a space
}

type ReachAccount struct {
	ID         int64
	SpaceID    int64
	Slug       string
	Identifier string
}

type ReachChannel struct {
	ID        int64
	AccountID *int64
	SpaceID   *int64
}

type ReachEvent struct {
	ID        int64
	ChannelID *int64
	AccountID *int64
	SpaceID   *int64
}

// A nil *Reach is no restriction at all.
type Reach struct {
	Accounts     map[int64]bool
	Spaces       map[int64]bool
	Channels     map[int64]bool
	Events       map[int64]bool
	AccountSlugs map[string]bool
	namedSpaces  map[int64]bool
	KeyID        int64 // the key it restricts, 0 when resolved from entries alone
}

// No entry gives nil: the key is unrestricted.
func ResolveReach(entries []ReachEntry, accounts []ReachAccount, channels []ReachChannel, events []ReachEvent) *Reach {
	if len(entries) == 0 {
		return nil
	}
	r := &Reach{Accounts: map[int64]bool{}, Spaces: map[int64]bool{}, Channels: map[int64]bool{},
		Events: map[int64]bool{}, AccountSlugs: map[string]bool{}, namedSpaces: map[int64]bool{}}
	namedAccounts := map[int64]bool{}
	for _, e := range entries {
		if e.SpaceID != 0 {
			r.namedSpaces[e.SpaceID] = true
			r.Spaces[e.SpaceID] = true
		}
		if e.AccountID != 0 {
			namedAccounts[e.AccountID] = true
		}
	}
	for _, a := range accounts {
		if namedAccounts[a.ID] || r.namedSpaces[a.SpaceID] {
			r.Accounts[a.ID] = true
			r.Spaces[a.SpaceID] = true
			r.AccountSlugs[a.Slug] = true
		}
	}
	for _, ch := range channels {
		if r.holdsPlace(ch.AccountID, ch.SpaceID) {
			r.Channels[ch.ID] = true
		}
	}
	for _, ev := range events {
		if r.HoldsEvent(ev.ChannelID, ev.AccountID, ev.SpaceID) {
			r.Events[ev.ID] = true
		}
	}
	return r
}

func (r *Reach) holdsPlace(accountID, spaceID *int64) bool {
	if accountID != nil {
		return r.Accounts[*accountID]
	}
	return spaceID != nil && r.namedSpaces[*spaceID]
}

// A nil reach holds everything.
func (r *Reach) HoldsChannel(id int64) bool {
	return r == nil || r.Channels[id]
}

// A nil reach holds everything.
func (r *Reach) HoldsEvent(channelID, accountID, spaceID *int64) bool {
	if r == nil {
		return true
	}
	if channelID != nil {
		return r.Channels[*channelID]
	}
	return r.holdsPlace(accountID, spaceID)
}

// A nil reach holds every account.
func (r *Reach) HoldsAccountSlug(slug string) bool {
	return r == nil || r.AccountSlugs[slug]
}

// A nil reach reads through any account; a reach reads only through an account it holds,
// never through a connector no account names.
func (r *Reach) HoldsSource(account *Compte) bool {
	return r == nil || (account != nil && r.AccountSlugs[account.Slug])
}

// On a trial database, naming no account or the demo connector asks for any account the reach holds.
func (r *Reach) HoldsTrialSource(asked, connector string) bool {
	if r == nil {
		return true
	}
	asked = strings.TrimSpace(asked)
	return len(r.AccountSlugs) > 0 && (asked == "" || asked == connector || r.AccountSlugs[asked])
}

// A nil reach keeps them all.
func (r *Reach) SourceTargetsInReach(targets []ConnectionTarget) []ConnectionTarget {
	if r == nil {
		return targets
	}
	kept := []ConnectionTarget{}
	for _, t := range targets {
		if r.HoldsSource(t.Account) {
			kept = append(kept, t)
		}
	}
	return kept
}

// So that a write never sees, counts or names another account (#931); a nil reach keeps them all.
func (r *Reach) AccountsInReach(accounts []Compte) []Compte {
	if r == nil {
		return accounts
	}
	kept := []Compte{}
	for i := range accounts {
		if r.HoldsSource(&accounts[i]) {
			kept = append(kept, accounts[i])
		}
	}
	return kept
}

func SortedIDs(set map[int64]bool) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func ResolveReachAccountRef(accounts []ReachAccount, ref string) []ReachAccount {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil
	}
	if IsAllDigits(trimmed) {
		if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			for _, a := range accounts {
				if a.ID == id {
					return []ReachAccount{a}
				}
			}
		}
	}
	var exact, folded []ReachAccount
	for _, a := range accounts {
		if a.Slug == trimmed {
			exact = append(exact, a)
		}
		if strings.EqualFold(a.Slug, trimmed) || (a.Identifier != "" && strings.EqualFold(a.Identifier, trimmed)) {
			folded = append(folded, a)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return folded
}

// People, topics, cases, rules, notes and the journal are not cut by space, so they stay out of a reach's search.
var ReachSearchTypes = []string{"message", "evenement", "proposition"} //nolint:misspell // internal table names, shared with Python

// An empty answer means nothing the call asked for is in reach.
func ReachSearchTypesOf(asked []string) []string {
	if len(asked) == 0 {
		asked = SearchQueryTypes
	}
	allowed := map[string]bool{}
	for _, t := range ReachSearchTypes {
		allowed[t] = true
	}
	out := []string{}
	for _, t := range asked {
		if allowed[t] {
			out = append(out, t)
		}
	}
	return out
}

func OutsideReachError(reason string) *AppError {
	return &AppError{Code: CodeOutsideReach, Reason: reason}
}
