package core

import "testing"

func cursorHolders() CursorHolders {
	return CursorHolders{2: nil, 3: {Channels: map[int64]bool{10: true}}, 4: nil}
}

func TestCheckpointCursorOfACall(t *testing.T) {
	for caller, want := range map[int64]int64{0: 0, 1: 0, 2: 2, 3: 3} {
		if got := CheckpointCursorKey(caller, cursorHolders()); got != want {
			t.Errorf("caller %d: cursor of %d, want %d", caller, got, want)
		}
	}
}

func TestEverySendBelongsToOneCheckpoint(t *testing.T) {
	holders := cursorHolders()
	readers := []KeyCaller{{ID: 9, Role: RoleOwner},
		{ID: 2, Role: RoleDrafter}, {ID: 3, Role: RoleDrafter}, {ID: 4, Role: RoleOwner}}
	for _, creator := range []int64{0, 1, 2, 3, 4, 9} {
		for _, channel := range []int64{0, 10, 11} {
			listed, counted := 0, 0
			for i, reader := range readers {
				if MayUseRow(creator, reader) && OnCheckpointPath(creator, channel, reader.ID, holders) {
					listed++
				}
				path := reader
				if i == 0 {
					path = KeyCaller{}
				}
				if InWakeupReports(path, creator, channel, holders) {
					counted++
				}
			}
			if listed != 1 || counted != 1 {
				t.Errorf("send of %d in %d: listed %d times, counted %d times", creator, channel, listed, counted)
			}
		}
	}
	if got := ReportCursor(3, 11, holders); got != MainWakeupKey {
		t.Errorf("a send its creator no longer sees stays with %d", got)
	}
	if !OnCheckpointPath(2, 10, MainWakeupKey, holders) {
		t.Error("a call without a key lists every send, as before")
	}
}

func TestReleasedCheckpointCursor(t *testing.T) {
	early, late := "2026-01-05T07:00:00Z", "2026-01-06T07:00:00Z"
	cases := []struct {
		name        string
		shared, own *string
		want        *string
		rewound     bool
	}{
		{"key behind", &late, &early, &early, true},
		{"key ahead", &early, &late, &early, false},
		{"key never closed", &late, nil, nil, true},
		{"shared never closed", nil, &late, nil, false},
		{"neither", nil, nil, nil, false},
	}
	for _, c := range cases {
		got, rewound := ReleasedCheckpointCursor(c.shared, c.own)
		if rewound != c.rewound || (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %v %v", c.name, got, rewound)
		}
	}
}

func TestReleasedNotedReadAt(t *testing.T) {
	prev := "2026-01-05T07:00:00Z"
	stale := "2026-01-05T06:59:59Z"
	early := "2026-01-05T07:30:00Z"
	late := "2026-01-05T08:00:00Z"
	junk := "not-a-date"

	cases := []struct {
		name                  string
		shared, own, previous *string
		want                  *string
	}{
		{"both valid shared older", &early, &late, &prev, &early},
		{"both valid own older", &late, &early, &prev, &early},
		{"only shared valid", &late, nil, &prev, &late},
		{"only own valid", nil, &early, &prev, &early},
		{"shared stale own nil cleans up", &stale, nil, &prev, nil},
		{"shared stale own valid keeps own", &stale, &early, &prev, &early},
		{"own stale shared valid keeps shared", &late, &stale, &prev, &late},
		{"both stale cleans up", &stale, &junk, &prev, nil},
		{"rewound to nil keeps older", &late, &early, nil, &early},
		{"equal to previous stays valid", &prev, nil, &prev, &prev},
		{"neither set", nil, nil, &prev, nil},
	}
	for _, c := range cases {
		got := ReleasedNotedReadAt(c.shared, c.own, c.previous)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestScheduleInReachNamesNoOtherTime(t *testing.T) {
	table := &ScheduleTable{
		Default: DefaultSchedule(),
		Spaces: map[string]ScheduleOverride{"in": {Times: []TimeOfDay{{Hour: 9}}},
			"out": {Times: []TimeOfDay{{Hour: 11}}}},
		Accounts: map[string]AccountSchedule{"mine": {Space: "out", Override: ScheduleOverride{Days: []int{0}}},
			"other": {Space: "out", Override: ScheduleOverride{Times: []TimeOfDay{{Hour: 15}}}}},
	}
	cut := table.InReach(map[string]bool{"in": true}, map[string]bool{"mine": true})
	got := map[int]bool{}
	for _, tod := range cut.AllCheckpointTimes() {
		got[tod.Hour] = true
	}
	if !got[9] || !got[11] || got[15] {
		t.Errorf("times in reach: %v", got)
	}
}

func TestCheckpointWakeupOfEachPathHasItsCount(t *testing.T) {
	state := WakeupState{Backlog: CheckpointBacklog{Reports: 9}}
	for path, reports := range map[int64]int64{MainWakeupKey: 4, 2: 1} {
		if got := pathState(state, path, WakeupPathState{Reports: reports}).Backlog.Reports; got != reports {
			t.Errorf("path %d: %d reports, want %d", path, got, reports)
		}
	}
}
