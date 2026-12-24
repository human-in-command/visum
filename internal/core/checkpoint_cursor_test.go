package core

import "testing"

// Keys 2 (unrestricted), 3 (reach: conversation 10) and 4 (owner) hold a cursor.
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

// Every unreported send is listed by exactly one cursor: the keys that hold one and the shared point add up to the
// whole, whatever the roles and the reaches.
func TestEverySendBelongsToOneCheckpoint(t *testing.T) {
	holders := cursorHolders()
	readers := []KeyCaller{{ID: 9, Role: RoleOwner}, // the shared point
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
	// 11 is what the account in reach inherits from its space; 15 belongs to another account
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
