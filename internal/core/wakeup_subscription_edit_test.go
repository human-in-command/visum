// Pure tests of the change of a key's wake-up subscriptions (visum#433).

package core

import (
	"slices"
	"testing"
)

func TestSubscriptionValueRoundTrip(t *testing.T) {
	for _, s := range []WakeupSubscription{onAccount(3, 7), onSpace(3, 2), onTopic(3, 11), onReason(3, WakeupOwner)} {
		got, ok := SubscriptionOf(3, s.Axis, s.Value())
		if !ok || got != s {
			t.Errorf("%+v reads back as %+v, %v", s, got, ok)
		}
	}
	for _, bad := range [][2]string{{"account", "x"}, {"account", "0"}, {"space", "-1"}, {"reason", "whim"}, {"person", "4"}} {
		if got, ok := SubscriptionOf(3, bad[0], bad[1]); ok {
			t.Errorf("%v reads as %+v", bad, got)
		}
	}
}

func TestAddAndRemoveSubscriptions(t *testing.T) {
	have := []WakeupSubscription{onAccount(1, 7), onReason(1, WakeupUrgent)}
	all, added := AddSubscriptions(have, []WakeupSubscription{onAccount(1, 7), onSpace(1, 2), onSpace(1, 2)})
	if !slices.Equal(added, []WakeupSubscription{onSpace(1, 2)}) || len(all) != 3 || len(have) != 2 {
		t.Errorf("add: all %+v, added %+v, have %+v", all, added, have)
	}
	left, removed := RemoveSubscriptions(all, []WakeupSubscription{onReason(1, WakeupUrgent), onTopic(1, 9)})
	if !slices.Equal(removed, []WakeupSubscription{onReason(1, WakeupUrgent)}) ||
		!slices.Equal(left, []WakeupSubscription{onAccount(1, 7), onSpace(1, 2)}) {
		t.Errorf("remove: left %+v, removed %+v", left, removed)
	}
}

func TestSubscriptionsOutOfReach(t *testing.T) {
	asked := []WakeupSubscription{onAccount(1, 7), onAccount(1, 8), onSpace(1, 2), onSpace(1, 3), onTopic(1, 9),
		onReason(1, WakeupUrgent), onReason(1, WakeupCheckpoint), onReason(1, WakeupHealth)}
	reach := &Reach{Accounts: map[int64]bool{7: true}, Spaces: map[int64]bool{2: true}}
	want := []WakeupSubscription{onAccount(1, 8), onSpace(1, 3), onReason(1, WakeupCheckpoint), onReason(1, WakeupHealth)}
	if got := SubscriptionsOutOfReach(asked, reach); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := SubscriptionsOutOfReach(asked, nil); got != nil {
		t.Errorf("without a reach: %+v", got)
	}
}
