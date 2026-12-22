// The dry run of a follow rule (visum#809): over the messages of a period, what the active rules decide
// today and what they would with the proposed one. Pure: rules and messages are values handed in.

package core

import (
	"cmp"
	"math"
	"slices"
)

// MaxFollowTestIDs bounds the messages named for one level change.
const MaxFollowTestIDs = 20

// FollowTestMessage is one stored message of the period, with what its level is resolved from.
type FollowTestMessage struct {
	ID          int64
	HumanAuthor bool // the author's declared nature is human
	Input       IncomingFollowInput
}

// FollowTestChange is the messages whose level would move from one to another; IDs are the first
// MaxFollowTestIDs in the order the messages are given.
type FollowTestChange struct {
	From, To string
	Count    int
	IDs      []int64
}

// FollowTestResult is what a proposed rule would do.
type FollowTestResult struct {
	Messages     int
	Decided      int // by the proposed rule
	DecidedHuman int
	Changes      []FollowTestChange
	Replaces     []int64 // the active rules it says the same thing as, which setting it would close
}

// CountFollowTest compares the level of each message under current with the level under current once
// proposed is set: the rules it replaces are gone, and on a full tie it loses as the newest rule would.
func CountFollowTest(current []FollowRule, proposed FollowConditionRule, messages []FollowTestMessage) FollowTestResult {
	newest := int64(math.MaxInt64)
	candidate := FollowRule{
		ID: &newest, Level: proposed.Level, Priority: proposed.Priority,
		Conditions: &FollowConditions{When: proposed.When, Unless: proposed.Unless},
	}
	out := FollowTestResult{Messages: len(messages), Changes: []FollowTestChange{}, Replaces: []int64{}}
	after := []FollowRule{}
	for _, rule := range current {
		if key, ok := FollowTargetKey(rule); ok && key == proposed.TargetKey() && rule.ID != nil {
			out.Replaces = append(out.Replaces, *rule.ID)
			continue
		}
		after = append(after, rule)
	}
	after = append(after, candidate)
	changes := map[[2]string]*FollowTestChange{}
	for _, m := range messages {
		today := ResolveIncomingFollow(current, m.Input)
		then := ResolveIncomingFollow(after, m.Input)
		if then.Rule != nil && then.Rule.ID != nil && *then.Rule.ID == newest {
			out.Decided++
			if m.HumanAuthor {
				out.DecidedHuman++
			}
		}
		if today.Level == then.Level {
			continue
		}
		key := [2]string{today.Level, then.Level}
		if changes[key] == nil {
			changes[key] = &FollowTestChange{From: today.Level, To: then.Level, IDs: []int64{}}
		}
		changes[key].Count++
		if len(changes[key].IDs) < MaxFollowTestIDs {
			changes[key].IDs = append(changes[key].IDs, m.ID)
		}
	}
	for _, change := range changes {
		out.Changes = append(out.Changes, *change)
	}
	slices.SortFunc(out.Changes, func(a, b FollowTestChange) int {
		return cmp.Or(cmp.Compare(followLevelRank(a.From), followLevelRank(b.From)),
			cmp.Compare(followLevelRank(a.To), followLevelRank(b.To)))
	})
	return out
}
