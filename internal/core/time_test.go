package core

import (
	"strings"
	"testing"
	"time"
)

// parisZone is the zone these cases are written for, whatever the zone of the machine running them.
func parisZone(t *testing.T) *time.Location {
	t.Helper()
	loc, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("load Europe/Paris: %v", err)
	}
	return loc
}

// mustParseUTC parses a fixture timestamp or fails the test.
func mustParseUTC(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := ParseUTC(s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return parsed
}

func TestParseUTCEquivalentForms(t *testing.T) {
	ref := mustParseUTC(t, "2026-10-16T09:59:04Z")
	for _, s := range []string{
		"2026-10-16T09:59:04+00:00",
		"2026-10-16T09:59:04", // naive means UTC
		"2026-10-16T11:59:04+02:00",
		"2026-10-16 09:59:04Z",
		"2026-10-16T09:59:04+0000",
		"2026-10-16t09:59:04z",
	} {
		if got := mustParseUTC(t, s); !got.Equal(ref) || got.Location() != time.UTC {
			t.Errorf("%q: got %v in %v, want %v in UTC", s, got, got.Location(), ref)
		}
	}
}

func TestParseUTCTruncatesTheSeventhFractionalDigit(t *testing.T) {
	// Graph renders seven digits; Python keeps six and drops the seventh, never rounding.
	got := mustParseUTC(t, "2026-10-16T09:59:04.1234567Z")
	if got.Nanosecond() != 123456000 {
		t.Errorf("nanoseconds: got %d, want 123456000 (truncated, not rounded)", got.Nanosecond())
	}
	got = mustParseUTC(t, "2026-10-16T09:59:04.9999999Z")
	if got.Nanosecond() != 999999000 {
		t.Errorf("nanoseconds: got %d, want 999999000", got.Nanosecond())
	}
	if got := mustParseUTC(t, "2026-10-16"); got.Hour() != 0 || got.Minute() != 0 {
		t.Errorf("a date alone: got %v, want midnight UTC", got)
	}
}

func TestParseUTCRefusesUnparseableValues(t *testing.T) {
	for _, s := range []string{"", "  ", "not-a-time", "2026-13-40T99:99:99Z", "2026-10-16T25:00:00Z"} {
		if _, err := ParseUTC(s); err == nil || !strings.Contains(err.Error(), "unparseable timestamp") {
			t.Errorf("%q: got error %v, want an unparseable timestamp refusal", s, err)
		}
	}
}

func TestGraphToUTCISO(t *testing.T) {
	for in, want := range map[string]string{
		"2026-10-16T09:59:04.1234567Z": "2026-10-16T09:59:04Z",
		"2026-10-16T09:59:04.0000000":  "2026-10-16T09:59:04Z",
		"2026-10-16T11:59:04.5+02:00":  "2026-10-16T09:59:04Z",
	} {
		if got, err := GraphToUTCISO(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestHumanInputReadsNaiveAsLocal(t *testing.T) {
	paris := parisZone(t)
	// No zone: wall time in the configured zone (Paris is UTC+2 on this date).
	got, err := HumanToUTCISO("2026-10-16T12:00", paris)
	if err != nil || got != "2026-10-16T10:00:00Z" {
		t.Errorf("naive: got %q, %v; want 2026-10-16T10:00:00Z", got, err)
	}
	// With Z or an offset: taken as written.
	got, err = HumanToUTCISO("2026-10-16T12:00Z", paris)
	if err != nil || got != "2026-10-16T12:00:00Z" {
		t.Errorf("zoned Z: got %q, %v; want 2026-10-16T12:00:00Z", got, err)
	}
	got, err = HumanToUTCISO("2026-10-16T12:00+05:00", paris)
	if err != nil || got != "2026-10-16T07:00:00Z" {
		t.Errorf("zoned offset: got %q, %v; want 2026-10-16T07:00:00Z", got, err)
	}
	if _, err := HumanToUTCISO("whenever", paris); err == nil {
		t.Error("an unreadable entered time is accepted")
	}
}

func TestLoadLocationIANANames(t *testing.T) {
	paris := parisZone(t)
	if paris.String() != "Europe/Paris" {
		t.Errorf("zone name: got %q, want Europe/Paris", paris.String())
	}
	// Winter offset is one hour, summer offset two: the loaded zone carries the DST rules.
	winter := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC).In(paris)
	summer := time.Date(2026, time.July, 15, 12, 0, 0, 0, time.UTC).In(paris)
	if _, off := winter.Zone(); off != 3600 {
		t.Errorf("winter offset: got %d, want 3600", off)
	}
	if _, off := summer.Zone(); off != 7200 {
		t.Errorf("summer offset: got %d, want 7200", off)
	}
	if _, err := LoadLocation("Mars/Olympus"); err == nil || !strings.Contains(err.Error(), "unknown timezone") ||
		!strings.Contains(err.Error(), "Mars/Olympus") {
		t.Errorf("unknown zone: got error %v, want an unknown timezone refusal naming it", err)
	}
	// An empty name is the system zone; a nil location is too, everywhere it is taken.
	loc, err := LoadLocation("")
	if err != nil || loc != time.Local {
		t.Errorf("empty zone: got %v, %v; want the system zone", loc, err)
	}
	if got := ToLocal(mustParseUTC(t, "2026-10-16T09:00:00Z"), nil); got.Location() != time.Local {
		t.Errorf("nil zone: got %v, want the system zone", got.Location())
	}
	if SystemLocation() != time.Local {
		t.Error("SystemLocation is not the system zone")
	}
	utc, err := LoadLocation("UTC")
	if err != nil {
		t.Fatalf("load UTC: %v", err)
	}
	if got := LocalISO(mustParseUTC(t, "2026-10-16T09:42:10Z"), utc); got != "2026-10-16T09:42+00:00" {
		t.Errorf("UTC rendering: got %q, want 2026-10-16T09:42+00:00", got)
	}
}

func TestSummerRenderingInParis(t *testing.T) {
	paris := parisZone(t)
	at := mustParseUTC(t, "2026-10-16T09:40:00Z")
	if got := ShortLocalTime(at, paris); got != "11:40" {
		t.Errorf("short time: got %q, want 11:40", got)
	}
	if got := LocalISO(mustParseUTC(t, "2026-10-16T09:42:10Z"), paris); got != "2026-10-16T11:42+02:00" {
		t.Errorf("local ISO: got %q, want 2026-10-16T11:42+02:00", got)
	}
	if got := ToUTCISO(ToLocal(at, paris)); got != "2026-10-16T09:40:00Z" {
		t.Errorf("round trip: got %q, want 2026-10-16T09:40:00Z", got)
	}
	if got := LocalDay(mustParseUTC(t, "2026-10-16T23:30:00Z"), paris); got != "2026-10-17" {
		t.Errorf("local day past midnight: got %q, want 2026-10-17", got)
	}
}

func TestAutumnClockChange(t *testing.T) {
	paris := parisZone(t)
	// On 2026-10-25 at 01:00 UTC, Paris goes from UTC+2 to UTC+1: 02:59 is followed by 02:00.
	before := ToLocal(mustParseUTC(t, "2026-10-25T00:59:00Z"), paris)
	after := ToLocal(mustParseUTC(t, "2026-10-25T01:00:00Z"), paris)
	if _, off := before.Zone(); off != 7200 {
		t.Errorf("before the change: offset %d, want 7200", off)
	}
	if _, off := after.Zone(); off != 3600 {
		t.Errorf("after the change: offset %d, want 3600", off)
	}
	if got := ShortLocalTime(mustParseUTC(t, "2026-10-25T00:59:00Z"), paris); got != "02:59" {
		t.Errorf("before: got %q, want 02:59", got)
	}
	if got := ShortLocalTime(mustParseUTC(t, "2026-10-25T01:00:00Z"), paris); got != "02:00" {
		t.Errorf("after: got %q, want 02:00", got)
	}
	if got := LocalISO(mustParseUTC(t, "2026-10-25T12:00:00Z"), paris); got != "2026-10-25T13:00+01:00" {
		t.Errorf("after: got %q, want 2026-10-25T13:00+01:00", got)
	}
}

func TestSpringClockChange(t *testing.T) {
	paris := parisZone(t)
	// On 2026-03-29 at 01:00 UTC, Paris goes from UTC+1 to UTC+2: 01:59 is followed by 03:00.
	if got := LocalISO(mustParseUTC(t, "2026-03-29T00:59:00Z"), paris); got != "2026-03-29T01:59+01:00" {
		t.Errorf("before: got %q, want 2026-03-29T01:59+01:00", got)
	}
	if got := LocalISO(mustParseUTC(t, "2026-03-29T01:00:00Z"), paris); got != "2026-03-29T03:00+02:00" {
		t.Errorf("after: got %q, want 2026-03-29T03:00+02:00", got)
	}
}

func TestInWindowBoundaries(t *testing.T) {
	paris := parisZone(t)
	// Friday 2026-10-16, Paris is UTC+2: the window is 06:00-18:00 UTC.
	for _, c := range []struct {
		at   string
		want bool
	}{
		{"2026-10-16T05:59:00Z", false}, // 07:59 local
		{"2026-10-16T06:00:00Z", true},  // 08:00
		{"2026-10-16T17:59:00Z", true},  // 19:59
		{"2026-10-16T18:00:00Z", false}, // 20:00
		{"2026-10-17T10:00:00Z", false}, // Saturday
		{"2026-10-18T10:00:00Z", false}, // Sunday
	} {
		if got := InWindow(mustParseUTC(t, c.at), paris, DefaultWindowStartHour, DefaultWindowEndHour, true); got != c.want {
			t.Errorf("%s: got %t, want %t", c.at, got, c.want)
		}
	}
	if !InWindow(mustParseUTC(t, "2026-10-17T10:00:00Z"), paris, 8, 20, false) {
		t.Error("a Saturday inside the hours is in the window when weekdays do not matter")
	}
}

func TestInWindowAfterTheClockChange(t *testing.T) {
	paris := parisZone(t)
	// Monday 2026-10-26, Paris is UTC+1 again: 08:00 local is 07:00 UTC.
	if InWindow(mustParseUTC(t, "2026-10-26T06:59:00Z"), paris, 8, 20, true) {
		t.Error("06:59 UTC is 07:59 local after the change: outside")
	}
	if !InWindow(mustParseUTC(t, "2026-10-26T07:00:00Z"), paris, 8, 20, true) {
		t.Error("07:00 UTC is 08:00 local after the change: inside")
	}
}

func TestCheckpointOfDay(t *testing.T) {
	paris := parisZone(t)
	schedule := DefaultCheckpointSchedule()
	for _, c := range []struct {
		at   string
		tol  int
		want string
	}{
		{"2026-10-16T06:00:00Z", DefaultCheckpointToleranceMinutes, "8h"},
		{"2026-10-16T06:04:00Z", DefaultCheckpointToleranceMinutes, "8h"},
		{"2026-10-16T06:05:00Z", DefaultCheckpointToleranceMinutes, "8h"},  // a pass at :05
		{"2026-10-16T06:10:00Z", DefaultCheckpointToleranceMinutes, "8h"},  // a pass at :10
		{"2026-10-16T06:11:59Z", DefaultCheckpointToleranceMinutes, "8h"},  // still inside
		{"2026-10-16T06:12:00Z", DefaultCheckpointToleranceMinutes, ""},    // exactly the tolerance: over
		{"2026-10-16T05:59:00Z", DefaultCheckpointToleranceMinutes, ""},    // before it rings
		{"2026-10-16T11:02:00Z", DefaultCheckpointToleranceMinutes, "13h"}, // 13:02 local, just rung
		{"2026-10-16T15:00:00Z", DefaultCheckpointToleranceMinutes, "17h"}, // 17:00 local
		{"2026-10-17T06:00:00Z", DefaultCheckpointToleranceMinutes, ""},    // Saturday
		{"2026-10-26T07:01:00Z", DefaultCheckpointToleranceMinutes, "8h"},  // Monday after the clock change
		{"2026-10-16T06:05:00Z", 5, ""},                                    // a five-minute tolerance is spent
		{"2026-10-16T06:00:00Z", 0, ""},                                    // no tolerance: never just rung
	} {
		if got := CheckpointOfDay(mustParseUTC(t, c.at), paris, schedule, c.tol); got != c.want {
			t.Errorf("%s (tolerance %d): got %q, want %q", c.at, c.tol, got, c.want)
		}
	}
	// A half-hour checkpoint is named with its minutes.
	half := CheckpointSchedule{
		Times: []TimeOfDay{{Hour: 12, Minute: 30}},
		Days:  []time.Weekday{time.Friday},
	}
	if got := CheckpointOfDay(mustParseUTC(t, "2026-10-16T10:31:00Z"), paris, half, 12); got != "12h30" {
		t.Errorf("half-hour checkpoint: got %q, want 12h30", got)
	}
	if got := CheckpointOfDay(mustParseUTC(t, "2026-10-16T06:00:00Z"), paris, CheckpointSchedule{}, 12); got != "" {
		t.Errorf("an empty schedule: got %q, want none", got)
	}
}

func TestCurrentCheckpoint(t *testing.T) {
	paris := parisZone(t)
	times := []TimeOfDay{{Hour: 17, Minute: 0}, {Hour: 8, Minute: 0}, {Hour: 13, Minute: 0}} // order does not matter
	for at, want := range map[string]string{
		"2026-10-16T05:00:00Z": "8h",  // 07:00 local: the first of the day
		"2026-10-16T06:00:00Z": "8h",  // just rung
		"2026-10-16T11:02:00Z": "13h", // 13:02 local
		"2026-10-16T16:00:00Z": "17h", // 18:00 local: the last rung
	} {
		if got := CurrentCheckpoint(mustParseUTC(t, at), paris, times); got != want {
			t.Errorf("%s: got %q, want %q", at, got, want)
		}
	}
	if got := CurrentCheckpoint(mustParseUTC(t, "2026-10-16T06:00:00Z"), paris, nil); got != "" {
		t.Errorf("no times: got %q, want none", got)
	}
}

func TestAddWorkingDays(t *testing.T) {
	paris := parisZone(t)
	// Friday 2026-10-16 12:00 local + 2 working days = Tuesday 12:00 local (UTC+2 throughout).
	got, err := AddWorkingDays("2026-10-16T10:00:00Z", 2, paris, nil)
	if err != nil || got != "2026-10-20T10:00:00Z" {
		t.Errorf("over a weekend: got %q, %v; want 2026-10-20T10:00:00Z", got, err)
	}
	// Across the clock change: Thursday 2026-10-22 12:00 local + 3 = Tuesday 12:00 local,
	// which is 11:00 UTC once Paris is back to UTC+1. The wall time is kept.
	got, err = AddWorkingDays("2026-10-22T10:00:00Z", 3, paris, nil)
	if err != nil || got != "2026-10-27T11:00:00Z" {
		t.Errorf("across the clock change: got %q, %v; want 2026-10-27T11:00:00Z", got, err)
	}
	// Spring change too: Friday 2026-03-27 12:00 local (UTC+1) + 1 = Monday 12:00 local (UTC+2) = 10:00Z.
	got, err = AddWorkingDays("2026-03-27T11:00:00Z", 1, paris, nil)
	if err != nil || got != "2026-03-30T10:00:00Z" {
		t.Errorf("across the spring change: got %q, %v; want 2026-03-30T10:00:00Z", got, err)
	}
	// Zero or negative moves nothing.
	for _, days := range []int{0, -3} {
		got, err = AddWorkingDays("2026-10-16T10:00:00Z", days, paris, nil)
		if err != nil || got != "2026-10-16T10:00:00Z" {
			t.Errorf("%d days: got %q, %v; want the same instant", days, got, err)
		}
	}
	// A custom working week: only Saturday counts.
	got, err = AddWorkingDays("2026-10-16T10:00:00Z", 1, paris, []time.Weekday{time.Saturday})
	if err != nil || got != "2026-10-17T10:00:00Z" {
		t.Errorf("Saturday only: got %q, %v; want 2026-10-17T10:00:00Z", got, err)
	}
	if _, err := AddWorkingDays("2026-10-16T10:00:00Z", 1, paris, []time.Weekday{time.Weekday(7)}); err == nil {
		t.Error("a weekday outside Sunday-Saturday is accepted (it would search forever)")
	}
	if _, err := AddWorkingDays("junk", 1, paris, nil); err == nil {
		t.Error("an unreadable start is accepted")
	}
}

func TestBoundSinceCheckpoint(t *testing.T) {
	paris := parisZone(t)
	now := mustParseUTC(t, "2026-10-16T10:00:00Z") // Friday 12:00 local
	// A previous checkpoint is the bound, as written.
	got, err := BoundSinceCheckpoint("2026-10-16T06:00:00.9999999Z", now, paris, "")
	if err != nil || got != "2026-10-16T06:00:00Z" {
		t.Errorf("previous checkpoint: got %q, %v; want 2026-10-16T06:00:00Z", got, err)
	}
	// None: local midnight yesterday (yesterday 00:00 local, UTC+2, is 22:00Z the day before).
	got, err = BoundSinceCheckpoint("", now, paris, "")
	if err != nil || got != "2026-10-14T22:00:00Z" {
		t.Errorf("midnight yesterday: got %q, %v; want 2026-10-14T22:00:00Z", got, err)
	}
	// A base created after that bound is the bound (never the beginning of time).
	got, err = BoundSinceCheckpoint("", now, paris, "2026-10-15T10:00:00Z")
	if err != nil || got != "2026-10-15T10:00:00Z" {
		t.Errorf("recent base: got %q, %v; want 2026-10-15T10:00:00Z", got, err)
	}
	// An older base changes nothing.
	got, err = BoundSinceCheckpoint("", now, paris, "2026-01-01T00:00:00Z")
	if err != nil || got != "2026-10-14T22:00:00Z" {
		t.Errorf("old base: got %q, %v; want 2026-10-14T22:00:00Z", got, err)
	}
	// Across the clock change: Monday 2026-10-26 local, yesterday is Sunday, whose local
	// midnight was still UTC+2 (the change happens at 03:00 local): 22:00Z on Saturday.
	got, err = BoundSinceCheckpoint("", mustParseUTC(t, "2026-10-26T12:00:00Z"), paris, "")
	if err != nil || got != "2026-10-24T22:00:00Z" {
		t.Errorf("midnight yesterday across the change: got %q, %v; want 2026-10-24T22:00:00Z", got, err)
	}
	if _, err := BoundSinceCheckpoint("junk", now, paris, ""); err == nil {
		t.Error("an unreadable previous checkpoint is accepted")
	}
	if _, err := BoundSinceCheckpoint("", now, paris, "junk"); err == nil {
		t.Error("an unreadable base creation is accepted")
	}
}

func TestTimeOfDayAndDefaultSchedule(t *testing.T) {
	tod, err := NewTimeOfDay(12, 30)
	if err != nil || tod.Label() != "12h30" || tod.Minutes() != 750 {
		t.Errorf("12:30: got %+v, %v; want label 12h30 and 750 minutes", tod, err)
	}
	tod, err = NewTimeOfDay(8, 0)
	if err != nil || tod.Label() != "8h" {
		t.Errorf("8:00: got %+v, %v; want label 8h", tod, err)
	}
	for _, hm := range [][2]int{{-1, 0}, {24, 0}, {8, 60}, {8, -1}} {
		if _, err := NewTimeOfDay(hm[0], hm[1]); err == nil {
			t.Errorf("%d:%02d is accepted as a wall time", hm[0], hm[1])
		}
	}
	schedule := DefaultCheckpointSchedule()
	if len(schedule.Times) != 3 || len(schedule.Days) != 5 ||
		schedule.Times[0].Label() != "8h" || schedule.Times[1].Label() != "13h" || schedule.Times[2].Label() != "17h" {
		t.Errorf("default schedule: got %+v", schedule)
	}
	// Each call hands out fresh slices: changing one changes no other.
	schedule.Times[0].Hour = 3
	if again := DefaultCheckpointSchedule(); again.Times[0].Hour != 8 {
		t.Error("the default schedule is shared between calls")
	}
}

func TestFallBackDSTFirstOccurrence(t *testing.T) {
	paris, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("LoadLocation(Europe/Paris): %v", err)
	}
	got, err := ParseHuman("2026-10-25 02:30", paris)
	if err != nil {
		t.Fatalf("ParseHuman(2026-10-25 02:30): %v", err)
	}
	if ToUTCISO(got) != "2026-10-25T00:30:00Z" {
		t.Errorf("ambiguous fall-back wall time: got %s, want 2026-10-25T00:30:00Z (fold=0)", ToUTCISO(got))
	}
	if local := LocalISO(got, paris); local != "2026-10-25T02:30+02:00" {
		t.Errorf("ambiguous fall-back local ISO: got %q, want 2026-10-25T02:30+02:00", local)
	}
}
