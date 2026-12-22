// The reach of a client key (#721): the spaces and accounts a key may read, and what of the database falls inside
// it. A key with no reach entry is unrestricted, as before; a key with a reach sees a conversation when its account
// is in reach, or, for a conversation with no account, when its space is. A space in reach brings every account it
// holds, resolved at each call, so an account added later to the space joins the reach. Deny by default: a key with
// a reach may run only the leaves of ReachAwareLeaves, the ones whose reads are cut to it; every other leaf is
// refused (`outside_reach`) until a later lot makes it reach-aware. Pure: the rows arrive with the call.

package core

import (
	"sort"
	"strconv"
	"strings"
)

// CodeOutsideReach refuses a call of a key with a reach: a leaf whose reads are not cut to a reach yet, or a
// target the reach does not hold.
const CodeOutsideReach = "outside_reach"

// ReachEntry is one row of a key's reach: a space or an account, never both.
type ReachEntry struct {
	SpaceID   int64 // 0 when the row names an account
	AccountID int64 // 0 when the row names a space
}

// ReachAccount is one account as the resolution reads it: its id, its space, and the names a call may give it.
type ReachAccount struct {
	ID         int64
	SpaceID    int64
	Slug       string
	Identifier string
}

// ReachChannel is one conversation as the resolution reads it: its account and its own space, each possibly
// absent.
type ReachChannel struct {
	ID        int64
	AccountID *int64
	SpaceID   *int64
}

// ReachEvent is one calendar event as the resolution reads it: its conversation, account and space, each possibly
// absent.
type ReachEvent struct {
	ID        int64
	ChannelID *int64
	AccountID *int64
	SpaceID   *int64
}

// Reach is the resolved reach of one key: the accounts it reaches (named, or held by a named space), the spaces it
// sees (named, or holding a reached account), the conversations and events in reach, and the slugs of the reached
// accounts, which the reads at the source go by. A nil *Reach is no restriction at all.
type Reach struct {
	Accounts     map[int64]bool
	Spaces       map[int64]bool
	Channels     map[int64]bool
	Events       map[int64]bool
	AccountSlugs map[string]bool
	namedSpaces  map[int64]bool
}

// ResolveReach resolves a key's reach entries against the accounts, conversations and events of the database. No
// entry answers nil: the key is unrestricted.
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

// holdsPlace is the rule of a conversation: its account in reach, or, with no account, its space named in reach.
func (r *Reach) holdsPlace(accountID, spaceID *int64) bool {
	if accountID != nil {
		return r.Accounts[*accountID]
	}
	return spaceID != nil && r.namedSpaces[*spaceID]
}

// HoldsChannel says a conversation is in reach; a nil reach holds everything.
func (r *Reach) HoldsChannel(id int64) bool {
	return r == nil || r.Channels[id]
}

// HoldsEvent says an event is in reach: by its conversation when it has one, else by its account, else by its
// space. A nil reach holds everything.
func (r *Reach) HoldsEvent(channelID, accountID, spaceID *int64) bool {
	if r == nil {
		return true
	}
	if channelID != nil {
		return r.Channels[*channelID]
	}
	return r.holdsPlace(accountID, spaceID)
}

// HoldsAccountSlug says an account, by its slug, is in reach; a nil reach holds every account.
func (r *Reach) HoldsAccountSlug(slug string) bool {
	return r == nil || r.AccountSlugs[slug]
}

// HoldsSource says a read at the source through this account stays in reach: a nil reach reads through any account;
// a reach reads only through an account it holds, never through a connector no account names.
func (r *Reach) HoldsSource(account *Compte) bool {
	return r == nil || (account != nil && r.AccountSlugs[account.Slug])
}

// SourceTargetsInReach keeps the source-read targets whose account the reach holds; a nil reach keeps them all.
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

// SortedIDs answers the ids of a set in ascending order, for a stable materialization.
func SortedIDs(set map[int64]bool) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// ResolveReachAccountRef finds the accounts a reference names: its id, else its exact slug, else its slug or its
// identifier compared case-insensitively. Several matches are ambiguous; none is unknown.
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

// reachAwareLeaves are the catalogue leaves whose reads are cut to a key's reach (#721, lot L1): a key with a reach
// runs these and only these. A leaf joins the list once every read it makes is cut and every write it makes stays
// inside the reach.
var reachAwareLeaves = map[string]bool{
	"welcome": true, "state": true, "to-handle": true, "brief": true,
	"wakeup list": true, "wakeup show": true,
	"message show": true, "message search": true, "context message": true, "search": true,
	"mail search": true, "mail thread": true,
	"agenda list":     true,
	"attachment list": true, "attachment read": true,
	"proposal list": true, "proposal show": true,
	"preflight list": true, "preflight show": true,
	"space list": true,
}

// ReachAwareLeaf says a key with a reach may run this catalogue leaf.
func ReachAwareLeaf(leaf string) bool { return reachAwareLeaves[leaf] }

// ReachAwareLeaves lists the reach-aware leaves, sorted, for the tests and the reference.
func ReachAwareLeaves() []string {
	out := make([]string, 0, len(reachAwareLeaves))
	for leaf := range reachAwareLeaves {
		out = append(out, leaf)
	}
	sort.Strings(out)
	return out
}

// ReachSearchTypes are the search tables a key with a reach may query: the ones the reach cuts. People, topics,
// cases, rules, notes and the journal are not partitioned by space and stay out of its search.
var ReachSearchTypes = []string{"message", "evenement", "proposition"} //nolint:misspell // internal table names, shared with Python

// ReachSearchTypesOf narrows the search types a call asks for (all of SearchQueryTypes when none) to the ones a
// key with a reach may query. An empty answer means nothing the call asked for is in reach.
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

// OutsideReachError is the `outside_reach` refusal with its reason.
func OutsideReachError(reason string) *AppError {
	return &AppError{Code: CodeOutsideReach, Reason: reason}
}
