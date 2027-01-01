package core

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func paris(t *testing.T) *time.Location {
	t.Helper()
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("load Europe/Paris: %v", err)
	}
	return loc
}

func TestCheckpointParsing(t *testing.T) {
	times, err := ParseCheckpointTimes("17:00, 08:00,13h", "times")
	if err != nil {
		t.Fatalf("times: %v", err)
	}
	want := []TimeOfDay{{Hour: 8}, {Hour: 13}, {Hour: 17}}
	if !sameTimes(times, want) {
		t.Errorf("times: %+v", times)
	}
	days, err := ParseCheckpointDays("fri-mon", "days")
	if err != nil || !reflect.DeepEqual(days, []int{0, 4, 5, 6}) {
		t.Errorf("a wrapping range: %v %v", days, err)
	}
	days, err = ParseCheckpointDays("sat, sun", "days")
	if err != nil || !reflect.DeepEqual(days, []int{5, 6}) {
		t.Errorf("a list: %v %v", days, err)
	}
	w, err := ParseWeeklyMoment("sun 19:00", "weekly_report")
	if err != nil || w.Day != 6 || w.Time != (TimeOfDay{Hour: 19}) {
		t.Errorf("weekly: %+v %v", w, err)
	}
	if got := (TimeOfDay{Hour: 12, Minute: 30}).Label(); got != "12h30" {
		t.Errorf("label: %q", got)
	}
	if got := FormatCheckpointDays([]int{0, 1, 2, 3, 4}); got != "mon-fri" {
		t.Errorf("days text: %q", got)
	}
	if got := FormatCheckpointDays([]int{5, 6}); got != "sat,sun" {
		t.Errorf("days text list: %q", got)
	}
}

func TestCheckpointUnreadableValuesAreRefused(t *testing.T) {
	if _, err := ParseCheckpointTimes("25:00", "times"); err == nil {
		t.Error("25:00 was accepted")
	}
	if _, err := ParseCheckpointTimes("", "times"); err == nil {
		t.Error("empty times were accepted")
	}
	if _, err := ParseCheckpointDays("monday-xyz", "days"); err == nil {
		t.Error("an unknown day was accepted")
	}
	if _, err := ParseWeeklyMoment("friday", "weekly_report"); err == nil {
		t.Error("a one-field weekly moment was accepted")
	}
}

func persoTable(t *testing.T) *ScheduleTable {
	t.Helper()
	f := mustParseINI(t, `
[space.personal]
checkpoint_times = 19:00
checkpoint_days = mon-sun
checkpoint_weekly_review = sun 19:00
[account.nadia-gmail]
space = personal
[account.marc-pro]
checkpoint_times = 12:30
`)
	table, err := ReadScheduleTable(f)
	if err != nil {
		t.Fatalf("read the schedule table: %v", err)
	}
	return table
}

func TestScopesAccountOverSpaceOverDefaults(t *testing.T) {
	table := persoTable(t)
	gmail := table.ResolveSchedule("nadia-gmail", "")
	if !sameTimes(gmail.Times, []TimeOfDay{{Hour: 19}}) {
		t.Errorf("account times follow its space: %+v", gmail.Times)
	}
	if !reflect.DeepEqual(gmail.Days, []int{0, 1, 2, 3, 4, 5, 6}) {
		t.Errorf("space days: %v", gmail.Days)
	}
	if gmail.WeeklyReview != (WeeklyMoment{Day: 6, Time: TimeOfDay{Hour: 19}}) {
		t.Errorf("space weekly review: %+v", gmail.WeeklyReview)
	}
	if gmail.WeeklyReport != (WeeklyMoment{Day: 4, Time: TimeOfDay{Hour: 17}}) {
		t.Errorf("weekly report is inherited from the defaults: %+v", gmail.WeeklyReport)
	}
	if got := WeeklyOutOfSchedule(gmail); !reflect.DeepEqual(got, []string{"weekly_report"}) {
		t.Errorf("a weekly moment outside the schedule never fires: %v", got)
	}
	pro := table.ResolveSchedule("marc-pro", "")
	if !sameTimes(pro.Times, []TimeOfDay{{Hour: 12, Minute: 30}}) {
		t.Errorf("account times win over the space: %+v", pro.Times)
	}
	unknown := table.ResolveSchedule("kofi-unknown", "")
	if !reflect.DeepEqual(unknown, table.ResolveSchedule("", "")) {
		t.Errorf("an unknown account falls back to the defaults")
	}
	scopes := table.Scopes()
	if len(scopes) != 3 || scopes[0].Kind != "default" || scopes[1].Kind != "space" ||
		scopes[1].Slug != "personal" || scopes[2].Kind != "account" || scopes[2].Slug != "marc-pro" {
		t.Errorf("scopes: %+v", scopes)
	}
}

func TestNoConfigurationIsTheBuiltInSchedule(t *testing.T) {
	table, err := ReadScheduleTable(NewINI())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	def := table.ResolveSchedule("", "")
	want := DefaultSchedule()
	if !reflect.DeepEqual(def, want) {
		t.Errorf("defaults: %+v", def)
	}
	if table.FirstCheckpoint() != "8h" {
		t.Errorf("first checkpoint: %q", table.FirstCheckpoint())
	}
	if got := FormatCheckpointDays(table.WorkingDays()); got != "mon-fri" {
		t.Errorf("working days: %q", got)
	}
}

func TestCheckpointDefaultSectionOverrides(t *testing.T) {
	table, err := ReadScheduleTable(mustParseINI(t, "[checkpoints]\ntimes = 9h\ndays = sat,sun\n"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	def := table.ResolveSchedule("", "")
	if !sameTimes(def.Times, []TimeOfDay{{Hour: 9}}) || !reflect.DeepEqual(def.Days, []int{5, 6}) {
		t.Errorf("[checkpoints] over the built-ins: %+v", def)
	}
}

func TestAMissedCheckpointIsCaughtUpOnce(t *testing.T) {
	loc := paris(t)
	h := DefaultSchedule()
	must := map[string]string{
		"2026-12-08T07:05:00Z": "8h",
		"2026-12-08T09:30:00Z": "8h",
		"2026-12-08T17:30:00Z": "17h",
		"2026-12-08T06:30:00Z": "",
		"2026-12-12T09:30:00Z": "",
	}
	for nowISO, want := range must {
		now, err := ParseUTC(nowISO)
		if err != nil {
			t.Fatalf("parse %s: %v", nowISO, err)
		}
		if got := CheckpointToEmit(now, loc, h, nil); got != want {
			t.Errorf("%s: got %q, want %q", nowISO, got, want)
		}
	}
	now, _ := ParseUTC("2026-12-08T09:30:00Z")
	if got := CheckpointToEmit(now, loc, h, []string{"8h"}); got != "" {
		t.Errorf("already considered: %q", got)
	}
	now, _ = ParseUTC("2026-12-08T17:30:00Z")
	if got := CheckpointToEmit(now, loc, h, []string{"8h"}); got != "17h" {
		t.Errorf("catch-up covers only the latest: %q", got)
	}
	if got := CheckpointToEmit(now, loc, h, []string{"17h"}); got != "" {
		t.Errorf("the latest considered: %q", got)
	}
}

func TestAcceptCheckpoint(t *testing.T) {
	table := persoTable(t)
	cases := map[string]string{
		"8h": "8h", "13h": "13h", "17h": "17h", "13:00": "13h",
		"current": "courant", "": "courant", "courant": "courant",
		"19:00": "19h", "12:30": "12h30",
		"21:00": "", "noon": "",
	}
	for in, want := range cases {
		if got := table.AcceptCheckpoint(in); got != want {
			t.Errorf("AcceptCheckpoint(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWeeklyMoments(t *testing.T) {
	loc := paris(t)
	h := DefaultSchedule()
	now, _ := ParseUTC("2026-12-11T16:00:00Z")
	if !IsWeeklyMoment("weekly_report", "17h", now, loc, h) {
		t.Error("Friday 17:00 is the weekly report")
	}
	nowThu, _ := ParseUTC("2026-12-10T16:00:00Z")
	if IsWeeklyMoment("weekly_report", "17h", nowThu, loc, h) {
		t.Error("a Thursday is not")
	}
	if IsWeeklyMoment("weekly_review", "17h", now, loc, h) {
		t.Error("17h is not the weekly review time")
	}
	table := persoTable(t)
	nowSun, _ := ParseUTC("2026-12-13T18:00:00Z")
	if !IsWeeklyMoment("weekly_review", "19h", nowSun, loc, table.ResolveSchedule("nadia-gmail", "")) {
		t.Error("the personal scope holds a Sunday review")
	}
	if got := table.NextWeeklyDate("weekly_review", nowSun, loc); got != "2026-12-13" {
		t.Errorf("next review date, today included: %q", got)
	}
}

func TestNextCheckpointsAcrossDaysAndZones(t *testing.T) {
	loc := paris(t)
	table := persoTable(t)
	gmail := table.ResolveSchedule("nadia-gmail", "")
	now, _ := ParseUTC("2026-12-11T18:30:00Z")
	got := NextCheckpoints(now, loc, gmail, 2)
	want := []string{"2026-12-12T19:00+01:00", "2026-12-13T19:00+01:00"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("next of the personal schedule: %v", got)
	}
	nowFri, _ := ParseUTC("2026-12-11T16:30:00Z")
	got = NextCheckpoints(nowFri, loc, table.ResolveSchedule("", ""), 2)
	want = []string{"2026-12-14T08:00+01:00", "2026-12-14T13:00+01:00"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("across the weekend: %v", got)
	}
}

func TestCheckpointOfDayAtAScope(t *testing.T) {
	table := persoTable(t)
	gmail := table.ResolveSchedule("nadia-gmail", "")
	now, _ := ParseUTC("2026-12-13T18:05:00Z")
	if got := CheckpointOfDay(now, paris(t), scheduleToTimes(gmail), DefaultCheckpointToleranceMinutes); got != "19h" {
		t.Errorf("a Sunday of the personal scope: %q", got)
	}
	ny, _ := LoadLocation("America/New_York")
	if got := CheckpointOfDay(now, ny, scheduleToTimes(gmail), DefaultCheckpointToleranceMinutes); got != "" {
		t.Errorf("13:05 in New York is no checkpoint: %q", got)
	}
	nowNY, _ := ParseUTC("2026-12-14T00:05:00Z")
	if got := CheckpointOfDay(nowNY, ny, scheduleToTimes(gmail), DefaultCheckpointToleranceMinutes); got != "19h" {
		t.Errorf("Sunday 19:05 in New York: %q", got)
	}
}

func TestCheckpointKeyUsesLocalDate(t *testing.T) {
	loc := paris(t)
	now, _ := ParseUTC("2026-12-14T23:30:00Z")
	if got := CheckpointKey("8h", now, loc); got != "2026-12-15 8h" {
		t.Errorf("Paris local day key: got %q, want %q", got, "2026-12-15 8h")
	}
	if got := CheckpointKey("12h30", now, time.UTC); got != "2026-12-14 12h30" {
		t.Errorf("UTC day key: got %q, want %q", got, "2026-12-14 12h30")
	}
}

func TestResolveCheckpointArgAndRefusals(t *testing.T) {
	loc := paris(t)
	table := persoTable(t)
	now, _ := ParseUTC("2026-12-14T13:30:00Z")

	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"", "13h", true},
		{"current", "13h", true},
		{"courant", "13h", true},
		{"08:00", "8h", true},
		{"12:30", "12h30", true},
		{"19h", "19h", true},
		{"3h", "", false},
		{"25:00", "", false},
		{"nope", "", false},
	}
	for _, tc := range cases {
		got, ok := ResolveCheckpointArg(table, tc.input, now, loc)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ResolveCheckpointArg(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}

	if got, ok := ResolveCheckpointArg(nil, "08:00", now, loc); !ok || got != "8h" {
		t.Errorf("nil table historical time: got (%q, %v), want (8h, true)", got, ok)
	}
	if _, ok := ResolveCheckpointArg(nil, "19h", now, loc); ok {
		t.Error("nil table must refuse non-default time 19h")
	}
}

func TestParseReadAtRefusesWhatIsNotAPastInstant(t *testing.T) {
	now := mustParseUTC(t, "2026-12-24T10:00:05Z")
	previous := "2026-12-24T09:00:00Z"
	at, err := ParseReadAt("2026-12-24T10:00:00Z", now, &previous)
	if err != nil || ToUTCISO(at) != "2026-12-24T10:00:00Z" {
		t.Fatalf("a read between the cursor and now: %v %v", at, err)
	}
	if _, err := ParseReadAt("2026-12-24T10:00:05Z", now, nil); err != nil {
		t.Errorf("the read at now is allowed: %v", err)
	}
	if _, err := ParseReadAt("2026-12-24T09:00:00Z", now, &previous); err != nil {
		t.Errorf("the read at the cursor is allowed: %v", err)
	}
	if _, err := ParseReadAt("2026-12-24T10:00:06Z", now, nil); !errors.Is(err, ErrReadAtFuture) {
		t.Errorf("a read after now: %v", err)
	}
	if _, err := ParseReadAt("2026-12-24T08:59:59Z", now, &previous); !errors.Is(err, ErrReadAtBeforePrevious) {
		t.Errorf("a read before the cursor: %v", err)
	}
	for _, text := range []string{"", "junk"} {
		if _, err := ParseReadAt(text, now, nil); !errors.Is(err, ErrReadAtInvalid) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestArrivedSinceKeepsTheSecondOfTheBaseOnlyOnTheFirstPoint(t *testing.T) {
	bound := mustParseUTC(t, "2026-12-24T10:00:00Z")
	same := bound
	earlier := bound.Add(-time.Second)
	later := bound.Add(time.Second)
	if !ArrivedSince(same, bound, true) {
		t.Error("the first point counts a message stored in the second of the base")
	}
	if ArrivedSince(earlier, bound, true) {
		t.Error("the first point counts a message stored before the base")
	}
	if ArrivedSince(same, bound, false) {
		t.Error("a later point counts a message at its own cursor twice")
	}
	if !ArrivedSince(later, bound, false) || !ArrivedSince(later, bound, true) {
		t.Error("a message after the bound is news of every point")
	}
}

func TestNextNotedReadAtKeepsOldestValidRead(t *testing.T) {
	prev := "2026-12-24T09:00:00Z"
	first := "2026-12-24T10:00:00Z"
	second := "2026-12-24T10:05:00Z"
	stale := "2026-12-24T08:59:59Z"
	future := "2026-12-24T10:05:01Z"
	junk := "not-a-date"

	cases := []struct {
		name              string
		current, previous *string
		nowISO            string
		want              string
	}{
		{"no noted read yet", nil, &prev, second, second},
		{"no noted read and no previous", nil, nil, first, first},
		{"second read keeps older valid", &first, &prev, second, first},
		{"second read without previous keeps older", &first, nil, second, first},
		{"current equal to previous stays valid", &prev, &prev, second, prev},
		{"current equal to now stays valid", &second, &prev, second, second},
		{"stale current before previous is replaced", &stale, &prev, second, second},
		{"future current after now is replaced", &future, &prev, second, second},
		{"unparseable current is replaced", &junk, &prev, second, second},
		{"unparseable previous falls back to now", &first, &junk, second, second},
		{"unparseable now returns now unchanged", &first, &prev, junk, junk},
	}
	for _, c := range cases {
		if got := NextNotedReadAt(c.current, c.previous, c.nowISO); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestResolveCheckpointCloseRead(t *testing.T) {
	prev := "2026-12-24T09:00:00Z"
	noted := "2026-12-24T10:00:00Z"
	explicit := "2026-12-24T10:02:00Z"
	now := mustParseUTC(t, "2026-12-24T10:05:00Z")
	nowISO := ToUTCISO(now)
	stale := "2026-12-24T08:59:59Z"
	future := "2026-12-24T10:05:01Z"
	junk := "junk"

	cases := []struct {
		name            string
		explicit        string
		noted           *string
		previous        *string
		wantISO         string
		wantUsedCurrent bool
		wantErr         error
	}{
		{"explicit wins over valid noted", explicit, &noted, &prev, explicit, false, nil},
		{"explicit wins over invalid noted", explicit, &junk, &prev, explicit, false, nil},
		{"explicit invalid is refused", "bad", &noted, &prev, "", false, ErrReadAtInvalid},
		{"explicit future is refused", future, &noted, &prev, "", false, ErrReadAtFuture},
		{"explicit before previous is refused", stale, &noted, &prev, "", false, ErrReadAtBeforePrevious},
		{"noted used when no explicit", "", &noted, &prev, noted, false, nil},
		{"noted without previous", "", &noted, nil, noted, false, nil},
		{"noted equal to previous", "", &prev, &prev, prev, false, nil},
		{"noted equal to now", "", &nowISO, &prev, nowISO, false, nil},
		{"no noted falls back to now", "", nil, &prev, nowISO, true, nil},
		{"no noted and no previous falls back to now", "", nil, nil, nowISO, true, nil},
		{"stale noted falls back to now", "", &stale, &prev, nowISO, true, nil},
		{"future noted falls back to now", "", &future, &prev, nowISO, true, nil},
		{"corrupt noted falls back to now", "", &junk, &prev, nowISO, true, nil},
	}
	for _, c := range cases {
		got, usedCurrent, err := ResolveCheckpointCloseRead(c.explicit, c.noted, now, c.previous)
		if c.wantErr != nil {
			if !errors.Is(err, c.wantErr) {
				t.Errorf("%s: err %v, want %v", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected err %v", c.name, err)
			continue
		}
		if ToUTCISO(got) != c.wantISO || usedCurrent != c.wantUsedCurrent {
			t.Errorf("%s: got (%s, usedCurrent=%v), want (%s, usedCurrent=%v)",
				c.name, ToUTCISO(got), usedCurrent, c.wantISO, c.wantUsedCurrent)
		}
	}
}
