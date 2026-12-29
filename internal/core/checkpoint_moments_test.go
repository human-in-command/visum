package core

import (
	"slices"
	"testing"
	"time"
)

func TestCheckpointMomentsDistinctAndAllTimes(t *testing.T) {
	base := Schedule{
		Times:        []TimeOfDay{{Hour: 17, Minute: 0}, {Hour: 9, Minute: 0}},
		Days:         []int{0, 1, 2, 3, 4},
		WeeklyReport: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17, Minute: 0}},
		WeeklyReview: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17, Minute: 0}},
	}
	sameTimesCopy := []TimeOfDay{{Hour: 17, Minute: 0}, {Hour: 9, Minute: 0}}
	sameDaysCopy := []int{0, 1, 2, 3, 4}
	altTimes := []TimeOfDay{{Hour: 12, Minute: 30}, {Hour: 9, Minute: 0}}
	table := &ScheduleTable{
		Default: base,
		Spaces: map[string]ScheduleOverride{
			"dup": {Times: sameTimesCopy, Days: sameDaysCopy},
			"alt": {Times: altTimes},
		},
		Accounts: map[string]AccountSchedule{
			"empty": {},
		},
	}

	distinct := table.DistinctSchedules()
	if len(distinct) != 2 {
		t.Fatalf("expected 2 distinct schedules, got %d", len(distinct))
	}
	allTimes := table.AllCheckpointTimes()
	wantTimes := []TimeOfDay{{Hour: 9, Minute: 0}, {Hour: 12, Minute: 30}, {Hour: 17, Minute: 0}}
	if !slices.Equal(allTimes, wantTimes) {
		t.Fatalf("AllCheckpointTimes: got %v, want %v", allTimes, wantTimes)
	}
	if table.FirstCheckpoint() != "17h" {
		t.Fatalf("FirstCheckpoint: got %q", table.FirstCheckpoint())
	}
	if !slices.Equal(table.WorkingDays(), []int{0, 1, 2, 3, 4}) {
		t.Fatalf("WorkingDays: got %v", table.WorkingDays())
	}
}

func TestCheckpointMomentsFormattingAndLabels(t *testing.T) {
	if got := FormatCheckpointTime(TimeOfDay{Hour: 9, Minute: 5}); got != "09:05" {
		t.Fatalf("FormatCheckpointTime: got %q", got)
	}
	if got := FormatCheckpointDays([]int{2, 0, 1}); got != WeekdayNames[0]+"-"+WeekdayNames[2] {
		t.Fatalf("contiguous days: got %q", got)
	}
	if got := FormatCheckpointDays([]int{4, 0}); got != WeekdayNames[0]+","+WeekdayNames[4] {
		t.Fatalf("non-contiguous days: got %q", got)
	}
	wm := WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17, Minute: 0}}
	if got := FormatWeeklyMoment(wm); got != WeekdayNames[4]+" 17:00" {
		t.Fatalf("FormatWeeklyMoment: got %q", got)
	}

	tod, ok := ParseCheckpointLabel("09:30")
	if !ok || tod.Hour != 9 || tod.Minute != 30 {
		t.Fatalf("ParseCheckpointLabel valid: (%+v, %v)", tod, ok)
	}
	if _, ok := ParseCheckpointLabel("invalid"); ok {
		t.Fatal("expected invalid checkpoint label to fail")
	}

	table := &ScheduleTable{
		Default: Schedule{
			Times: []TimeOfDay{{Hour: 9, Minute: 0}, {Hour: 17, Minute: 0}},
			Days:  []int{0, 1, 2, 3, 4},
		},
	}
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if got := table.CurrentCheckpointLabel(now, time.UTC); got == "" {
		t.Fatal("expected non-empty CurrentCheckpointLabel")
	}
	if got := table.AcceptCheckpoint(""); got != "courant" {
		t.Fatalf("empty AcceptCheckpoint: got %q", got)
	}
	if got := table.AcceptCheckpoint("09:00"); got != "9h" {
		t.Fatalf("configured AcceptCheckpoint: got %q", got)
	}
	if got := table.AcceptCheckpoint("23:59"); got != "" {
		t.Fatalf("unconfigured AcceptCheckpoint: got %q", got)
	}
	if key := CheckpointKey("09:00", now, time.UTC); key != "2026-12-29 09:00" {
		t.Fatalf("CheckpointKey: got %q", key)
	}
	if resolved, ok := ResolveCheckpointArg(nil, "courant", now, time.UTC); !ok || resolved == "" {
		t.Fatalf("ResolveCheckpointArg nil table courant: (%q, %v)", resolved, ok)
	}
}

func TestCheckpointMomentsKeyOrderAndCoverage(t *testing.T) {
	if _, ok := checkpointKeyOrder("bad"); ok {
		t.Fatal("expected missing space to fail")
	}
	if _, ok := checkpointKeyOrder("not-a-date 09:00"); ok {
		t.Fatal("expected bad date to fail")
	}
	if _, ok := checkpointKeyOrder("2026-12-29 bad"); ok {
		t.Fatal("expected bad time label to fail")
	}
	order, ok := checkpointKeyOrder("2026-12-29 09:30")
	if !ok || order != "2026-12-29 0570" {
		t.Fatalf("checkpointKeyOrder: (%q, %v)", order, ok)
	}
	if got := LaterCheckpointKey("2026-12-29 17:00", "2026-12-29 09:00"); got != "2026-12-29 17:00" {
		t.Fatalf("LaterCheckpointKey kept earlier: got %q", got)
	}
	if got := LaterCheckpointKey("unreadable", "2026-12-29 09:00"); got != "2026-12-29 09:00" {
		t.Fatalf("LaterCheckpointKey unreadable: got %q", got)
	}
	if CheckpointKeyCovered("", "2026-12-29 09:00") {
		t.Fatal("expected empty closed key not to cover candidate")
	}
	if !CheckpointKeyCovered("2026-12-29 17:00", "2026-12-29 09:00") {
		t.Fatal("expected later closed key to cover earlier candidate")
	}
}

func TestCheckpointMomentsDueWeeklyAndNext(t *testing.T) {
	sched := Schedule{
		Times:        []TimeOfDay{{Hour: 9, Minute: 0}, {Hour: 17, Minute: 0}},
		Days:         []int{0, 1, 2, 3, 4},
		WeeklyReport: WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17, Minute: 0}},
		WeeklyReview: WeeklyMoment{Day: 5, Time: TimeOfDay{Hour: 18, Minute: 0}},
	}
	sunday := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if got := DueCheckpoint(sunday, time.UTC, sched); got != "" {
		t.Fatalf("non-working day DueCheckpoint: got %q", got)
	}
	tuesdayEarly := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	if got := DueCheckpoint(tuesdayEarly, time.UTC, sched); got != "" {
		t.Fatalf("before first checkpoint DueCheckpoint: got %q", got)
	}
	tuesdayLate := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	if got := DueCheckpoint(tuesdayLate, time.UTC, sched); got != "9h" {
		t.Fatalf("after 09:00 DueCheckpoint: got %q", got)
	}
	if got := CheckpointToEmit(tuesdayLate, time.UTC, sched, []string{"9h"}); got != "" {
		t.Fatalf("already-done CheckpointToEmit: got %q", got)
	}
	if got := CheckpointToEmit(tuesdayLate, time.UTC, sched, nil); got != "9h" {
		t.Fatalf("missed CheckpointToEmit: got %q", got)
	}

	friday := time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)
	if !IsWeeklyMoment("weekly_report", "17h", friday, time.UTC, sched) {
		t.Fatal("expected weekly_report moment to match")
	}
	if IsWeeklyMoment("unknown", "17:00", friday, time.UTC, sched) {
		t.Fatal("expected unknown weekly key not to match")
	}
	out := WeeklyOutOfSchedule(sched)
	if !slices.Equal(out, []string{"weekly_review"}) {
		t.Fatalf("WeeklyOutOfSchedule: got %v, want [weekly_review]", out)
	}

	table := &ScheduleTable{Default: sched}
	if got := table.NextWeeklyDate("weekly_report", tuesdayEarly, time.UTC); got != "2027-01-01" {
		t.Fatalf("NextWeeklyDate weekly_report: got %q", got)
	}
	if got := table.NextWeeklyDate("unknown", tuesdayEarly, time.UTC); got != "" {
		t.Fatalf("NextWeeklyDate unknown: got %q", got)
	}
	next := NextCheckpoints(tuesdayEarly, time.UTC, sched, 3)
	if len(next) != 3 {
		t.Fatalf("NextCheckpoints: got %d (%v), want 3", len(next), next)
	}
	if empty := NextCheckpoints(tuesdayEarly, time.UTC, Schedule{}, 3); len(empty) != 0 {
		t.Fatalf("empty schedule NextCheckpoints: got %v", empty)
	}
}
