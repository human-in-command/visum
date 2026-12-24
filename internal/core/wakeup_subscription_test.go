package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// routeFacts places message id in a conversation, its account and its space, with its topics.
func routeFacts(id, channel, account, space int64, topics ...int64) WakeupRouteMessage {
	return WakeupRouteMessage{
		WakeupMessage: WakeupMessage{ID: id, ChannelID: channel, ReceivedAt: wakeAt(int(id))},
		AccountID:     &account, SpaceID: &space, TopicIDs: topics,
	}
}

func routeTable(messages ...WakeupRouteMessage) map[int64]WakeupRouteMessage {
	out := map[int64]WakeupRouteMessage{}
	for _, m := range messages {
		out[m.ID] = m
	}
	return out
}

func onAccount(key, id int64) WakeupSubscription {
	return WakeupSubscription{KeyID: key, Axis: SubscriptionAccount, TargetID: id}
}
func onSpace(key, id int64) WakeupSubscription {
	return WakeupSubscription{KeyID: key, Axis: SubscriptionSpace, TargetID: id}
}
func onTopic(key, id int64) WakeupSubscription {
	return WakeupSubscription{KeyID: key, Axis: SubscriptionTopic, TargetID: id}
}
func onReason(key int64, reason string) WakeupSubscription {
	return WakeupSubscription{KeyID: key, Axis: SubscriptionReason, Reason: reason}
}

// routedIDs reads a routing as the message ids of each key, per reason.
func routedIDs(routed []RoutedWakeup) map[int64]map[string][]int64 {
	out := map[int64]map[string][]int64{}
	for _, r := range routed {
		if out[r.KeyID] == nil {
			out[r.KeyID] = map[string][]int64{}
		}
		out[r.KeyID][r.Wakeup.Reason] = append([]int64{}, r.Wakeup.MessageIDs...)
	}
	return out
}

func route(t *testing.T, wakeups []PlannedWakeup, routing WakeupRouting) []RoutedWakeup {
	t.Helper()
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	routed, err := RouteWakeups(wakeups, routing, tr)
	if err != nil {
		t.Fatal(err)
	}
	return routed
}

func incomingWakeup(ids ...int64) []PlannedWakeup {
	return []PlannedWakeup{{Reason: WakeupIncoming, MessageIDs: ids, Detail: "planned"}}
}

func TestRouteWakeupsWithoutSubscriptionChangesNothing(t *testing.T) {
	open := int64(7)
	wakeups := []PlannedWakeup{
		{Reason: WakeupOwner, MessageIDs: []int64{1}, Detail: "owner"},
		{Reason: WakeupIncoming, MessageIDs: []int64{2, 3}, MergeInto: &open, Detail: "planned"},
		{Reason: WakeupCheckpoint, MessageIDs: []int64{}, MergeInto: &open, Detail: "checkpoint"},
	}
	routed := route(t, wakeups, WakeupRouting{Keys: []WakeupKey{{ID: 1, Label: "one"}}})
	got := []PlannedWakeup{}
	for _, r := range routed {
		if r.KeyID != MainWakeupKey || r.CardPrefix != "" {
			t.Errorf("share of key %d, prefix %q: want the main path", r.KeyID, r.CardPrefix)
		}
		got = append(got, r.Wakeup)
	}
	if !reflect.DeepEqual(got, wakeups) {
		t.Errorf("got %+v, want the plan unchanged %+v", got, wakeups)
	}
}

func TestRouteWakeupsByAxis(t *testing.T) {
	facts := routeTable(routeFacts(1, 10, 100, 1000, 5), routeFacts(2, 20, 200, 2000))
	qualify := routeFacts(3, 30, 300, 3000)
	qualify.TopicsToQualify = []int64{6}
	facts[3] = qualify
	for name, c := range map[string]struct {
		subscription WakeupSubscription
		taken, rest  []int64
	}{
		"account":          {onAccount(1, 100), []int64{1}, []int64{2, 3}},
		"space":            {onSpace(1, 2000), []int64{2}, []int64{1, 3}},
		"topic":            {onTopic(1, 5), []int64{1}, []int64{2, 3}},
		"topic to qualify": {onTopic(1, 6), []int64{3}, []int64{1, 2}},
		"reason":           {onReason(1, WakeupIncoming), []int64{1, 2, 3}, nil},
		"no match":         {onSpace(1, 9999), nil, []int64{1, 2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			got := routedIDs(route(t, incomingWakeup(1, 2, 3), WakeupRouting{Keys: []WakeupKey{{ID: 1}},
				Subscriptions: []WakeupSubscription{c.subscription}, Messages: facts}))
			want := map[int64]map[string][]int64{}
			if c.taken != nil {
				want[1] = map[string][]int64{WakeupIncoming: c.taken}
			}
			if c.rest != nil {
				want[MainWakeupKey] = map[string][]int64{WakeupIncoming: c.rest}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestRouteWakeupsCountsOnceForEachKey(t *testing.T) {
	routed := route(t, incomingWakeup(1), WakeupRouting{
		Keys:          []WakeupKey{{ID: 2}, {ID: 1}},
		Subscriptions: []WakeupSubscription{onAccount(1, 100), onSpace(1, 1000), onSpace(2, 1000)},
		Messages:      routeTable(routeFacts(1, 10, 100, 1000)),
	})
	want := map[int64]map[string][]int64{1: {WakeupIncoming: {1}}, 2: {WakeupIncoming: {1}}}
	if got := routedIDs(routed); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if routed[0].KeyID != 1 || routed[0].Wakeup.Detail != "planned" {
		t.Errorf("first share %+v: want key 1 with the planned text", routed[0])
	}
}

func TestRouteWakeupsOwnerReason(t *testing.T) {
	open := int64(9)
	wakeups := []PlannedWakeup{{Reason: WakeupOwner, MessageIDs: []int64{1}, Detail: "owner"}}
	facts := routeTable(routeFacts(1, 10, 100, 1000))
	routed := route(t, wakeups, WakeupRouting{
		Keys:          []WakeupKey{{ID: 1, Label: "one", OpenOwnerWakeupID: &open}, {ID: 2, Label: "two"}, {ID: 3}},
		Subscriptions: []WakeupSubscription{onReason(1, WakeupOwner), onReason(2, WakeupOwner), onSpace(3, 1000)},
		Messages:      facts,
	})
	if len(routed) != 2 || routed[0].CardPrefix != "one" || routed[1].CardPrefix != "two" {
		t.Fatalf("got %+v, want keys 1 and 2, each prefixed with its label", routed)
	}
	if routed[0].Wakeup.MergeInto == nil || *routed[0].Wakeup.MergeInto != open || routed[1].Wakeup.MergeInto != nil {
		t.Errorf("each key merges into its own open owner wake-up, got %+v", routed)
	}
	alone := route(t, wakeups, WakeupRouting{Keys: []WakeupKey{{ID: 3}},
		Subscriptions: []WakeupSubscription{onSpace(3, 1000)}, Messages: facts})
	if len(alone) != 1 || alone[0].KeyID != MainWakeupKey {
		t.Errorf("got %+v: with no key on the owner reason, the main path", alone)
	}
}

func TestRouteWakeupsOpenWakeupPerKey(t *testing.T) {
	mainOpen, keyOpen := int64(1), int64(2)
	wakeups := []PlannedWakeup{{Reason: WakeupIncoming, MessageIDs: []int64{1, 2}, MergeInto: &mainOpen}}
	routed := route(t, wakeups, WakeupRouting{
		Keys:          []WakeupKey{{ID: 1, OpenWakeupID: &keyOpen}},
		Subscriptions: []WakeupSubscription{onSpace(1, 1000)},
		Messages:      routeTable(routeFacts(1, 10, 100, 1000), routeFacts(2, 20, 200, 2000)),
	})
	if len(routed) != 2 || *routed[0].Wakeup.MergeInto != mainOpen || *routed[1].Wakeup.MergeInto != keyOpen {
		t.Errorf("got %+v, want the main path and the key each merging into its own", routed)
	}
}

func TestRouteWakeupsReachShrinksAfterSubscribing(t *testing.T) {
	accounts := []ReachAccount{{ID: 100, SpaceID: 1000}, {ID: 200, SpaceID: 2000}}
	channels := []ReachChannel{{ID: 10, AccountID: &accounts[0].ID}, {ID: 20, AccountID: &accounts[1].ID}}
	routing := WakeupRouting{
		Subscriptions: []WakeupSubscription{onReason(1, WakeupIncoming), onAccount(1, 200)},
		Messages:      routeTable(routeFacts(1, 10, 100, 1000), routeFacts(2, 20, 200, 2000)),
	}
	for name, c := range map[string]struct {
		entries []ReachEntry
		want    map[int64]map[string][]int64
	}{
		"when it subscribed": {[]ReachEntry{{AccountID: 100}, {AccountID: 200}},
			map[int64]map[string][]int64{1: {WakeupIncoming: {1, 2}}}},
		"after it shrank": {[]ReachEntry{{AccountID: 100}},
			map[int64]map[string][]int64{1: {WakeupIncoming: {1}}, MainWakeupKey: {WakeupIncoming: {2}}}},
	} {
		t.Run(name, func(t *testing.T) {
			routing.Keys = []WakeupKey{{ID: 1, Reach: ResolveReach(c.entries, accounts, channels, nil)}}
			if got := routedIDs(route(t, incomingWakeup(1, 2), routing)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestRouteWakeupsFallBackToMain(t *testing.T) {
	facts := routeTable(routeFacts(1, 10, 100, 1000))
	subscriptions := []WakeupSubscription{onReason(1, WakeupIncoming), onReason(1, WakeupCheckpoint)}
	checkpoint := []PlannedWakeup{{Reason: WakeupCheckpoint, MessageIDs: []int64{}, Detail: "checkpoint"}}
	reached := &Reach{Channels: map[int64]bool{10: true}}
	for name, c := range map[string]struct {
		key     WakeupKey
		wakeups []PlannedWakeup
		want    int64
	}{
		"revoked key":                   {WakeupKey{ID: 1, Revoked: true}, incomingWakeup(1), MainWakeupKey},
		"message without facts":         {WakeupKey{ID: 1}, incomingWakeup(2), MainWakeupKey},
		"checkpoint":                    {WakeupKey{ID: 1}, checkpoint, 1},
		"checkpoint, revoked key":       {WakeupKey{ID: 1, Revoked: true}, checkpoint, MainWakeupKey},
		"message in the reach of a key": {WakeupKey{ID: 1, Reach: reached}, incomingWakeup(1), 1},
	} {
		t.Run(name, func(t *testing.T) {
			routed := route(t, c.wakeups, WakeupRouting{Keys: []WakeupKey{c.key},
				Subscriptions: subscriptions, Messages: facts})
			if len(routed) != 1 || routed[0].KeyID != c.want {
				t.Errorf("got %+v, want key %d alone", routed, c.want)
			}
		})
	}
}

// A key with a reach takes nothing of a checkpoint from the main path (visum#912). Its share still carries the main
// path's text here: PlanWakeupsByKey keeps it only for a plan made of the key's own counts.
func TestACheckpointOfAKeyWithAReachLeavesTheMainPathIts(t *testing.T) {
	routing := WakeupRouting{Keys: []WakeupKey{{ID: 1, Reach: &Reach{}}},
		Subscriptions: []WakeupSubscription{onReason(1, WakeupCheckpoint)}}
	checkpoint := []PlannedWakeup{{Reason: WakeupCheckpoint, MessageIDs: []int64{}, Detail: "checkpoint"}}
	routed := route(t, checkpoint, routing)
	if len(routed) != 2 || routed[0].KeyID != MainWakeupKey || routed[1].KeyID != 1 {
		t.Errorf("got %+v, want the main path and the key", routed)
	}
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	// with no checkpoint of its own the key is told nothing, never the installation's numbers
	plan, err := PlanWakeupsByKey(WakeupState{Now: "2026-01-05T08:00:00Z", Zone: time.UTC, Checkpoint: "8h",
		Backlog: CheckpointBacklog{NotUrgent: 7}}, nil, routing, tr)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Paths) != 2 || len(plan.Paths[1].Wakeups) != 0 {
		t.Errorf("got %+v, want no wake-up for the key", plan.Paths)
	}
}

func TestRouteWakeupsCutTextCountsTheShareOnly(t *testing.T) {
	owners := routeFacts(3, 10, 100, 1000)
	owners.Owner, owners.Incoming = true, false
	facts := routeTable(routeFacts(1, 10, 100, 1000), routeFacts(2, 20, 200, 2000), owners)
	routed := route(t, incomingWakeup(1, 2, 3), WakeupRouting{Keys: []WakeupKey{{ID: 1}},
		Subscriptions: []WakeupSubscription{onSpace(1, 1000)}, Messages: facts})
	if len(routed) != 2 {
		t.Fatalf("got %+v, want two shares", routed)
	}
	for i, want := range []string{"1 ", "(1 message(s), 1 conversation(s)): only the owner's messages are requests"} {
		if detail := routed[1].Wakeup.Detail; !strings.Contains(detail, want) {
			t.Errorf("part %d of the key's text %q does not hold %q", i, detail, want)
		}
	}
	if detail := routed[0].Wakeup.Detail; detail == "planned" || strings.Contains(detail, "owner") {
		t.Errorf("main text %q: want its own message alone", detail)
	}
}

func TestAKeyIsNotWokenByReasonForTheAutomaticChannelOfAnother(t *testing.T) {
	wakeups := incomingWakeup(1, 2)
	wakeups[0].Reason = WakeupAutoChannel
	fact := func(id int64, others ...int64) WakeupRouteMessage {
		return WakeupRouteMessage{WakeupMessage: WakeupMessage{ID: id, ChannelID: id}, AutoForOthers: others}
	}
	routed := routedIDs(route(t, wakeups, WakeupRouting{
		Keys: []WakeupKey{{ID: 4}, {ID: 5}, {ID: 6}},
		Subscriptions: []WakeupSubscription{
			{KeyID: 4, Axis: SubscriptionReason, Reason: WakeupAutoChannel},
			{KeyID: 5, Axis: SubscriptionReason, Reason: WakeupAutoChannel},
			{KeyID: 6, Axis: SubscriptionReason, Reason: WakeupIncoming},
		},
		Messages: map[int64]WakeupRouteMessage{1: fact(1, 5, 6), 2: fact(2, 4, 5)},
	}))
	want := map[int64]map[string][]int64{4: {WakeupAutoChannel: {1}}, 6: {WakeupAutoChannel: {1}},
		MainWakeupKey: {WakeupAutoChannel: {2}}}
	if !reflect.DeepEqual(routed, want) {
		t.Errorf("got %v, want %v: message 1 is automatic for key 4 only, message 2 for key 6 only", routed, want)
	}
}
