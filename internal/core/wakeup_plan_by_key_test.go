// Pure tests of the plan path by path (visum#433): the pace and the open wake-up are kept per key, a message that waits
// for one key still wakes the others, and an install with no subscription plans as before.

package core

import (
	"reflect"
	"slices"
	"testing"
)

func planByKey(t *testing.T, state WakeupState, own map[int64]WakeupPathState, routing WakeupRouting) RoutedWakeupPlan {
	t.Helper()
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanWakeupsByKey(state, own, routing, tr)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// pathIDs reads a plan as the messages each path is woken for.
func pathIDs(plan RoutedWakeupPlan) map[int64][]int64 {
	out := map[int64][]int64{}
	for _, p := range plan.Paths {
		if ids := plannedMessageIDs(p.Wakeups); len(ids) > 0 {
			out[p.KeyID] = ids
		}
	}
	return out
}

func postponedIDs(plan RoutedWakeupPlan) []int64 {
	ids := []int64{}
	for _, p := range plan.Postponed {
		ids = append(ids, p.MessageIDs...)
	}
	return ids
}

// groupMessage is a message of a group that does not name the owner: a pace may hold it.
func groupMessage(id, channel int64, seconds int) WakeupMessage {
	unnamed := false
	return WakeupMessage{ID: id, ChannelID: channel, ChannelType: ChannelTypeGroupChat, ReceivedAt: wakeAt(seconds),
		Incoming: true, MentionsOwner: &unnamed}
}

func placed(m WakeupMessage, account, space int64) WakeupRouteMessage {
	return WakeupRouteMessage{WakeupMessage: m, AccountID: &account, SpaceID: &space}
}

func TestPlanByKeyWithoutSubscriptionIsThePlan(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	open := int64(9)
	state := WakeupState{Now: wakeAt(3600), OpenWakeupID: &open, CalmMinutes: 2,
		NewMessages: []WakeupMessage{groupMessage(1, 10, 0), groupMessage(2, 20, 3590)}}
	want, err := PlanWakeups(state, tr)
	if err != nil {
		t.Fatal(err)
	}
	got := planByKey(t, state, nil, WakeupRouting{Keys: []WakeupKey{{ID: 1}}})
	if len(got.Paths) != 1 || got.Paths[0].KeyID != MainWakeupKey ||
		!reflect.DeepEqual(got.Paths[0].Wakeups, want.Wakeups) || !reflect.DeepEqual(got.Postponed, want.Postponed) {
		t.Errorf("got %+v, want the plan %+v", got, want)
	}
	if !slices.Equal(got.Done, []int64{1}) {
		t.Errorf("done: %v", got.Done)
	}
}

func TestPaceIsKeptPerKey(t *testing.T) {
	m := groupMessage(1, 10, 3600)
	state := WakeupState{Now: wakeAt(3600), NewMessages: []WakeupMessage{m}}
	pace := func(last string) map[int64]ConversationPace {
		return map[int64]ConversationPace{10: {Minutes: 30, LastWakeupAt: last}}
	}
	routing := WakeupRouting{
		Keys:          []WakeupKey{{ID: 1}, {ID: 2}},
		Subscriptions: []WakeupSubscription{onSpace(1, 1000), onAccount(2, 100)},
		Messages:      map[int64]WakeupRouteMessage{1: placed(m, 100, 1000)},
	}
	own := map[int64]WakeupPathState{1: {Paces: pace(wakeAt(3000))}, 2: {Paces: pace(wakeAt(0))}}

	first := planByKey(t, state, own, routing)
	if got := pathIDs(first); !reflect.DeepEqual(got, map[int64][]int64{2: {1}}) {
		t.Errorf("only the key whose own pace has run out is woken: %v", got)
	}
	if !slices.Equal(postponedIDs(first), []int64{1}) || len(first.Done) != 0 {
		t.Errorf("the message still waits for key 1: postponed %v, done %v", postponedIDs(first), first.Done)
	}

	// The next pass, once the pace of key 1 has run out: key 2 has the message already.
	waiting := m
	waiting.PostponedAt = wakeAt(3600)
	state = WakeupState{Now: wakeAt(5000), PostponedMessages: []WakeupMessage{waiting}}
	own = map[int64]WakeupPathState{1: {Paces: pace(wakeAt(3000))},
		2: {Paces: pace(wakeAt(3600)), Delivered: map[int64]bool{1: true}}}
	second := planByKey(t, state, own, routing)
	if got := pathIDs(second); !reflect.DeepEqual(got, map[int64][]int64{1: {1}}) {
		t.Errorf("the message is told once to each key: %v", got)
	}
	if len(second.Postponed) != 0 || !slices.Equal(second.Done, []int64{1}) {
		t.Errorf("nothing waits any more: postponed %v, done %v", postponedIDs(second), second.Done)
	}
}

func TestPaceOfTheMainPathDoesNotHoldAKey(t *testing.T) {
	mine, other := groupMessage(1, 10, 3600), groupMessage(2, 20, 3600)
	held := ConversationPace{Minutes: 30, LastWakeupAt: wakeAt(3000)}
	state := WakeupState{Now: wakeAt(3600), NewMessages: []WakeupMessage{mine, other},
		Paces: map[int64]ConversationPace{10: held, 20: held}}
	plan := planByKey(t, state, nil, WakeupRouting{
		Keys: []WakeupKey{{ID: 1}}, Subscriptions: []WakeupSubscription{onSpace(1, 1000)},
		Messages: map[int64]WakeupRouteMessage{1: placed(mine, 100, 1000), 2: placed(other, 200, 2000)},
	})
	if got := pathIDs(plan); !reflect.DeepEqual(got, map[int64][]int64{1: {1}}) {
		t.Errorf("got %v", got)
	}
	if !slices.Equal(postponedIDs(plan), []int64{2}) {
		t.Errorf("only the message of the main path waits: %v", postponedIDs(plan))
	}
}

func TestOpenWakeupIsKeptPerKey(t *testing.T) {
	mine, other := groupMessage(1, 10, 3600), groupMessage(2, 20, 3600)
	notes := WakeupMessage{ID: 3, ChannelID: 30, ReceivedAt: wakeAt(3600), OwnerNotes: true}
	mainOpen, keyOpen, keyOwner := int64(50), int64(60), int64(61)
	state := WakeupState{Now: wakeAt(3600), NewMessages: []WakeupMessage{mine, other, notes}, OpenWakeupID: &mainOpen}
	plan := planByKey(t, state, map[int64]WakeupPathState{1: {OpenWakeupID: &keyOpen, OpenOwnerWakeupID: &keyOwner}},
		WakeupRouting{
			Keys:          []WakeupKey{{ID: 1, OpenWakeupID: &keyOpen, OpenOwnerWakeupID: &keyOwner}, {ID: 2}},
			Subscriptions: []WakeupSubscription{onSpace(1, 1000), onReason(1, WakeupOwner), onReason(2, WakeupOwner)},
			Messages: map[int64]WakeupRouteMessage{1: placed(mine, 100, 1000), 2: placed(other, 200, 2000),
				3: placed(notes, 100, 1000)},
		})
	merges := map[int64]map[string]*int64{}
	for _, p := range plan.Paths {
		merges[p.KeyID] = map[string]*int64{}
		for _, w := range p.Wakeups {
			merges[p.KeyID][w.Reason] = w.MergeInto
		}
	}
	want := map[int64]map[string]*int64{
		MainWakeupKey: {WakeupIncoming: &mainOpen},
		1:             {WakeupOwner: &keyOwner, WakeupIncoming: &keyOpen},
		2:             {WakeupOwner: nil},
	}
	if !reflect.DeepEqual(merges, want) {
		t.Errorf("got %+v, want %+v", merges, want)
	}
}

func TestMessageDeliveredToEveryPathStopsWaiting(t *testing.T) {
	m := groupMessage(1, 10, 0)
	m.PostponedAt = wakeAt(0)
	routing := WakeupRouting{Keys: []WakeupKey{{ID: 1}}, Subscriptions: []WakeupSubscription{onSpace(1, 1000)},
		Messages: map[int64]WakeupRouteMessage{1: placed(m, 100, 1000)}}
	state := WakeupState{Now: wakeAt(3600), PostponedMessages: []WakeupMessage{m}, OutsideHours: true}
	if plan := planByKey(t, state, nil, routing); len(plan.Done) != 0 {
		t.Errorf("out of hours an undelivered message keeps waiting: done %v", plan.Done)
	}
	plan := planByKey(t, state, map[int64]WakeupPathState{1: {Delivered: map[int64]bool{1: true}}}, routing)
	if !slices.Equal(plan.Done, []int64{1}) || len(pathIDs(plan)) != 0 {
		t.Errorf("already delivered: done %v, planned %v", plan.Done, pathIDs(plan))
	}
}
