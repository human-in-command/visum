package core

import (
	"strings"
	"testing"
	"time"
)

// A key with a reach that subscribed to checkpoints is woken with its own counts, never the installation's.
func TestAKeyWithAReachGetsItsOwnCheckpoint(t *testing.T) {
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	routing := WakeupRouting{
		Keys:          []WakeupKey{{ID: 2, Label: "work", Reach: &Reach{}}},
		Subscriptions: []WakeupSubscription{{KeyID: 2, Axis: SubscriptionReason, Reason: WakeupCheckpoint}},
	}
	state := WakeupState{Now: "2026-01-05T08:00:00Z", Zone: time.UTC, Checkpoint: "8h",
		Backlog: CheckpointBacklog{NotUrgent: 7}}
	for name, c := range map[string]struct {
		own  OwnCheckpoint
		woke bool
	}{
		"something of its own": {OwnCheckpoint{Point: "8h", Backlog: CheckpointBacklog{NotUrgent: 2}}, true},
		"empty":                {OwnCheckpoint{Point: "8h"}, false},
		"none due":             {OwnCheckpoint{Backlog: CheckpointBacklog{NotUrgent: 2}}, false},
	} {
		plan, err := PlanWakeupsByKey(state, map[int64]WakeupPathState{2: {Checkpoint: &c.own}}, routing, tr)
		if err != nil {
			t.Fatal(err)
		}
		main, key := plan.Paths[0], plan.Paths[1]
		if len(main.Wakeups) != 1 {
			t.Errorf("%s: the main path keeps its checkpoint, got %+v", name, main.Wakeups)
		}
		if got := len(key.Wakeups) == 1; got != c.woke {
			t.Errorf("%s: woken %v, want %v", name, got, c.woke)
		}
		if c.woke && (key.Point != "8h" || key.Wakeups[0].Detail != "8h checkpoint: non_urgents=2") {
			t.Errorf("%s: got %q %q", name, key.Point, key.Wakeups[0].Detail)
		}
	}
}

// Every unreported send is announced by exactly one checkpoint wake-up, the one of the path that lists it: with the
// keys of cursorHolders all woken for checkpoints, whether or not one without a reach takes the whole point.
func TestEverySendIsAnnouncedOnce(t *testing.T) {
	tr, err := NewTranslator(DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	holders := cursorHolders()
	for name, subscribed := range map[string][]int64{"unrestricted keys take the point": {2, 3, 4}, "limited only": {3}} {
		routing := WakeupRouting{}
		taking := CursorHolders{}
		for _, id := range subscribed {
			taking[id] = holders[id]
			routing.Keys = append(routing.Keys, WakeupKey{ID: id, Reach: holders[id]})
			routing.Subscriptions = append(routing.Subscriptions,
				WakeupSubscription{KeyID: id, Axis: SubscriptionReason, Reason: WakeupCheckpoint})
		}
		for _, creator := range []int64{0, 2, 3, 4, 9} {
			for _, channel := range []int64{10, 11} {
				own := map[int64]WakeupPathState{}
				for _, path := range append([]int64{MainWakeupKey}, subscribed...) {
					state := WakeupPathState{}
					if InWakeupReports(KeyCaller{ID: path, Role: RoleDrafter}, creator, channel, taking) {
						state.Reports = 1
					}
					if holders[path] != nil { // a key with a reach counts its own checkpoint
						state.Checkpoint = &OwnCheckpoint{Point: "8h", Backlog: CheckpointBacklog{Reports: state.Reports}}
					}
					own[path] = state
				}
				plan, err := PlanWakeupsByKey(WakeupState{Now: "2026-01-05T08:00:00Z", Zone: time.UTC, Checkpoint: "8h",
					Backlog: CheckpointBacklog{Reports: 1}}, own, routing, tr)
				if err != nil {
					t.Fatal(err)
				}
				announced := 0
				for _, path := range plan.Paths {
					for _, w := range path.Wakeups {
						if strings.Contains(w.Detail, "=1") {
							announced++
						}
					}
				}
				if announced != 1 {
					t.Errorf("%s: send of %d in %d announced %d times", name, creator, channel, announced)
				}
			}
		}
	}
}

func TestScheduleRingingAtALabel(t *testing.T) {
	s := DefaultSchedule()
	if !RingsAtLabel(s, 0, "8h") || RingsAtLabel(s, 5, "8h") || RingsAtLabel(s, 0, "9h") {
		t.Error("a checkpoint label is not read against the schedule")
	}
}
