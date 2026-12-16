// Unit tests of the agenda windows and bounds: local day ranges, daylight-saving midnights, all-day
// bounds read at local midnight, living events and absent ones.

package core

import (
	"testing"
)

func agendaStrPtr(s string) *string { return &s }

func TestDayWindowAndDatesWindow(t *testing.T) {
	loc := parisZone(t)
	start, end, err := DayWindow("2026-10-24..2026-10-26", loc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if start != "2026-10-23T22:00:00Z" || end != "2026-10-26T23:00:00Z" { // DST ends inside: 25h day
		t.Fatalf("day window: %s -> %s", start, end)
	}
	if _, _, err := DayWindow("2026-02-30", loc, 0); err == nil {
		t.Fatal("a day that does not exist is refused")
	}
	if _, _, err := DayWindow("2026-10-26..2026-10-24", loc, 0); err == nil {
		t.Fatal("a reversed range is refused")
	}
	if _, _, err := DayWindow("2026-01-01..2027-06-01", loc, 30); err == nil {
		t.Fatal("an overlong range is refused")
	}
	if _, _, err := DayWindow("next week", loc, 0); err == nil {
		t.Fatal("an unreadable day is refused")
	}
	dStart, dEnd, err := DatesWindow("2026-12-11", "2026-12-11", loc)
	if err != nil || dStart != "2026-12-10T23:00:00Z" || dEnd != "2026-12-11T23:00:00Z" {
		t.Fatalf("dates window: %s -> %s (%v)", dStart, dEnd, err)
	}
	if _, _, err := DatesWindow("2026-12-12", "2026-12-11", loc); err == nil {
		t.Fatal("--to before --from is refused")
	}
}

func TestDaysWindowParseAndReread(t *testing.T) {
	loc := parisZone(t)
	start, end, err := DaysWindow("2026-10-25T10:00:00Z", 2, 0, loc)
	if err != nil {
		t.Fatal(err)
	}
	if start != "2026-10-24T22:00:00Z" || end != "2026-10-26T23:00:00Z" {
		t.Fatalf("days window: %s -> %s", start, end)
	}
	parsed, err := ParseAgendaTime("2026-12-11 14:00", loc)
	if err != nil || parsed != "2026-12-11T13:00:00Z" {
		t.Fatalf("naive time in loc: %s (%v)", parsed, err)
	}
	parsed, err = ParseAgendaTime("2026-12-11T14:00+02:00", loc)
	if err != nil || parsed != "2026-12-11T12:00:00Z" {
		t.Fatalf("offset time: %s (%v)", parsed, err)
	}
	if _, err := ParseAgendaTime("tomorrow", loc); err == nil {
		t.Fatal("an unreadable time is refused")
	}
	if !NeedsAgendaReread(nil, "2026-12-11T10:00:00Z", 14, 5, loc) {
		t.Fatal("an absent row is to re-read")
	}
	seen := "2026-12-11T09:00:00Z"
	inside := AgendaEvent{Ref: "r1", StartISO: "2026-12-12T09:00:00Z", SeenAt: &seen}
	if NeedsAgendaReread(&inside, "2026-12-11T10:00:00Z", 14, 5, loc) {
		t.Fatal("inside the collection window: kept")
	}
	far := AgendaEvent{Ref: "r2", StartISO: "2027-02-01T09:00:00Z", SeenAt: &seen}
	if !NeedsAgendaReread(&far, "2026-12-11T10:00:00Z", 14, 5, loc) {
		t.Fatal("outside and stale: to re-read")
	}
	fresh := "2026-12-11T09:58:00Z"
	far.SeenAt = &fresh
	if NeedsAgendaReread(&far, "2026-12-11T10:00:00Z", 14, 5, loc) {
		t.Fatal("outside but fresh: kept")
	}
}

func TestEventBoundsAllDayAndLiving(t *testing.T) {
	loc := parisZone(t)
	allDay := AgendaEvent{ID: 1, AllDay: true, StartISO: "2026-12-11T00:00:00Z", EndISO: "2026-12-12T00:00:00Z"}
	start, end, err := EventBounds(allDay, loc)
	if err != nil {
		t.Fatal(err)
	}
	if ToUTCISO(start) != "2026-12-10T23:00:00Z" || ToUTCISO(end) != "2026-12-11T23:00:00Z" {
		t.Fatalf("all-day bounds: %s -> %s", ToUTCISO(start), ToUTCISO(end))
	}
	seen := "2026-12-11T06:00:00Z"
	events := []AgendaEvent{
		{ID: 1, Ref: "gone", StartISO: "2026-12-11T10:00:00Z", EndISO: "2026-12-11T11:00:00Z", SeenAt: agendaStrPtr("2026-12-10T06:00:00Z")},
		{ID: 2, Ref: "kept", StartISO: "2026-12-11T10:00:00Z", EndISO: "2026-12-11T11:00:00Z", SeenAt: &seen},
		{ID: 3, Ref: "far", StartISO: "2027-02-01T10:00:00Z", EndISO: "2027-02-01T11:00:00Z"},
		{ID: 4, Ref: "past", StartISO: "2026-12-01T10:00:00Z", EndISO: "2026-12-01T11:00:00Z"},
	}
	living, err := LivingEvents(events, "2026-12-11T06:00:00Z", "2026-12-25T23:00:00Z", loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(living) != 3 || living[0].Ref != "kept" || living[1].Ref != "far" || living[2].Ref != "past" {
		t.Fatalf("living: %+v", living)
	}
	all, err := LivingEvents(events, "", "", loc)
	if err != nil || len(all) != 4 {
		t.Fatalf("no anchor keeps everything: %v %d", err, len(all))
	}
	absent, err := AbsentKnownEvents(events, map[string]bool{"kept": true},
		"2026-12-11T00:00:00Z", "2027-03-01T00:00:00Z", "2026-12-11T06:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(absent) != 1 || absent[0].Ref != "gone" {
		t.Fatalf("absent: %+v", absent)
	}
}
