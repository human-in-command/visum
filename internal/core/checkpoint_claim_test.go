package core

import (
	"slices"
	"testing"
)

// Conversation 10 is of the home account, 11 of the work one, 12 of neither.
func TestWhoCountsAConversationAtACheckpoint(t *testing.T) {
	home, work := int64(100), int64(200)
	channels := []ClaimChannel{{ID: 10, AccountID: &home}, {ID: 11, AccountID: &work}, {ID: 12}}
	checkpoints := func(id int64) WakeupSubscription {
		return WakeupSubscription{KeyID: id, Axis: SubscriptionReason, Reason: WakeupCheckpoint}
	}
	account := func(id, target int64) WakeupSubscription {
		return WakeupSubscription{KeyID: id, Axis: SubscriptionAccount, TargetID: target}
	}
	limited := &Reach{Channels: map[int64]bool{11: true}}
	for name, c := range map[string]struct {
		keys   []WakeupKey
		subs   []WakeupSubscription
		counts map[int64][]int64
	}{
		"no subscription": {nil, nil, map[int64][]int64{0: {10, 11, 12}}},
		"checkpoints only, alone": {[]WakeupKey{{ID: 1}}, []WakeupSubscription{checkpoints(1)},
			map[int64][]int64{1: {10, 11, 12}}},
		"checkpoints only, beside a limited key": {[]WakeupKey{{ID: 1}, {ID: 2, Reach: limited}},
			[]WakeupSubscription{checkpoints(1), checkpoints(2)}, map[int64][]int64{1: {10, 12}, 0: {10, 12}}},
		"its account, beside a limited key": {[]WakeupKey{{ID: 1}, {ID: 2, Reach: limited}},
			[]WakeupSubscription{checkpoints(1), account(1, home), checkpoints(2)}, map[int64][]int64{1: {10, 12}}},
		"two unlimited keys, one account each": {[]WakeupKey{{ID: 1}, {ID: 3}},
			[]WakeupSubscription{checkpoints(1), account(1, home), checkpoints(3), account(3, work)},
			map[int64][]int64{1: {10, 12}, 3: {11, 12}}},
		"a key not woken for checkpoints takes nothing": {[]WakeupKey{{ID: 1}, {ID: 3}},
			[]WakeupSubscription{checkpoints(1), account(3, work)}, map[int64][]int64{1: {10, 11, 12}}},
	} {
		claims := CheckpointClaims(c.keys, c.subs, channels)
		for key, want := range c.counts {
			got := []int64{}
			for _, channel := range channels {
				if CountsAtCheckpoint(key, channel.ID, claims) {
					got = append(got, channel.ID)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: key %d counts %v, want %v", name, key, got, want)
			}
		}
	}
}
