package core

import (
	"testing"
	"time"
)

func TestTheRulesOfAKeyReplaceTheCommonOnesOnItsPathOnly(t *testing.T) {
	common := WakeupMessage{ID: 1, Urgency: "immediate", AutoMandate: true}
	state := WakeupState{NewMessages: []WakeupMessage{common}, PostponedMessages: []WakeupMessage{common}}
	ofKey := pathState(state, 7, WakeupPathState{Follows: map[int64]KeyFollow{1: {Urgency: "aucune", Silent: true}}})
	for _, m := range []WakeupMessage{ofKey.NewMessages[0], ofKey.PostponedMessages[0]} {
		if m.Urgency != "aucune" || m.AutoMandate {
			t.Fatalf("the key reads its own level, and no mandate wakes a silent message: %+v", m)
		}
	}
	if state.NewMessages[0].Urgency != "immediate" || state.PostponedMessages[0].Urgency != "immediate" {
		t.Fatalf("the common state moved: %+v", state)
	}
}

func TestAKeyTakesANewMessageOnlyWhenItsOwnRuleWakesIt(t *testing.T) {
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	account := int64(3)
	message := WakeupMessage{ID: 1, ChannelID: 5, ChannelType: ChannelTypeChat1a1, ReceivedAt: "2026-01-05T07:59:00Z",
		Urgency: "immediate"}
	routing := WakeupRouting{
		Keys:          []WakeupKey{{ID: 7, Label: "work"}},
		Subscriptions: []WakeupSubscription{{KeyID: 7, Axis: SubscriptionAccount, TargetID: account}},
		Messages:      map[int64]WakeupRouteMessage{1: {WakeupMessage: message, AccountID: &account}},
	}
	state := WakeupState{Now: "2026-01-05T08:00:00Z", Zone: time.UTC, NewMessages: []WakeupMessage{message}}
	for name, c := range map[string]struct {
		follows map[int64]KeyFollow
		woken   int64
	}{
		"no rule of its own": {nil, 7},
		"muted or watched":   {map[int64]KeyFollow{1: {Urgency: "aucune", Silent: true}}, MainWakeupKey},
		"lowered":            {map[int64]KeyFollow{1: {Urgency: "point"}}, MainWakeupKey},
		"still waking":       {map[int64]KeyFollow{1: {Urgency: "immediate"}}, 7},
	} {
		plan, err := PlanWakeupsByKey(state, map[int64]WakeupPathState{7: {Follows: c.follows}}, routing, tr)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range plan.Paths {
			if got := len(path.Wakeups) > 0; got != (path.KeyID == c.woken) {
				t.Errorf("%s: path %d woken %v, want only %d: %+v", name, path.KeyID, got, c.woken, path.Wakeups)
			}
		}
	}
}

func TestTheMainCheckpointCountsWhatEveryClaimantIsSilentOn(t *testing.T) {
	claims := map[int64]map[int64]bool{7: {5: true}, 8: {5: true}}
	for name, c := range map[string]struct {
		silent map[int64]bool
		want   bool
	}{
		"both silent": {map[int64]bool{7: true, 8: true}, true},
		"one counts":  {map[int64]bool{7: true}, false},
		"none":        {nil, false},
	} {
		if got := SilentForEveryClaimant(5, c.silent, claims); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if SilentForEveryClaimant(6, map[int64]bool{7: true}, claims) {
		t.Error("a conversation nobody claims is already the main path's")
	}
}
