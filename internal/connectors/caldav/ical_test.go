package caldav

import (
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestICalUnfoldUnescapeAndAllDayDuration(t *testing.T) {
	raw := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\n" +
		"UID:ev-allday\r\n" +
		"SUMMARY:Budget\\, Q1\\;\r\n  Review\\\\Plan\r\n" +
		"DTSTART;VALUE=DATE:20260120\r\n" +
		"DESCRIPTION:Line 1\\nLine 2\r\n" +
		"ATTENDEE;CN=\"Dupont, Alex\";ROLE=OPT-PARTICIPANT;PARTSTAT=TENTATIVE:mailto:alex@example.test\r\n" +
		"ATTENDEE;CUTYPE=RESOURCE;PARTSTAT=NEEDS-ACTION:mailto:room-a@example.test\r\n" +
		"ORGANIZER;CN=Camille Demo:mailto:camille.demo@example.test\r\n" +
		"TRANSP:TRANSPARENT\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"

	cal := caldavCalendar{ID: "work", Name: "Work"}
	events, _, err := parseICalToSourceEvents(raw, cal, []string{"camille.demo@example.test"}, time.UTC,
		time.Date(2026, 1, 19, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 22, 0, 0, 0, 0, time.UTC))
	if err != nil || len(events) != 1 {
		t.Fatalf("got events=%+v err=%v", events, err)
	}
	ev := events[0]
	if !ev.AllDay || ev.Start != "2026-01-20T00:00:00Z" || ev.End != "2026-01-21T00:00:00Z" {
		t.Fatalf("unexpected dates: %+v", ev)
	}
	if ev.Subject != "Budget, Q1; Review\\Plan" || ev.ShownAs != "free" || !ev.OwnerOrganizes || ev.OwnerAnswer != "organizer" {
		t.Fatalf("unexpected fields: %+v", ev)
	}
	if len(ev.Attendees) != 2 || ev.Attendees[0].Role != optionalAttendee || ev.Attendees[0].Answer != "tentativelyAccepted" ||
		ev.Attendees[1].Role != resourceAttendee || ev.Attendees[1].Answer != "notResponded" {
		t.Fatalf("unexpected attendees: %+v", ev.Attendees)
	}
}

func TestICalTZIDAndDuration(t *testing.T) {
	raw := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ev-tz\r\nSUMMARY:Sync\r\n" +
		"DTSTART;TZID=Europe/Paris:20260120T090000\r\nDURATION:PT1H30M\r\n" +
		"URL:https://meet.google.com/abc-defg-hij\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	cal := caldavCalendar{ID: "work", Name: "Work"}
	events, _, err := parseICalToSourceEvents(raw, cal, nil, time.UTC, time.Time{}, time.Time{})
	if err != nil || len(events) != 1 {
		t.Fatalf("got events=%+v err=%v", events, err)
	}
	if events[0].Start != "2026-01-20T08:00:00Z" || events[0].End != "2026-01-20T09:30:00Z" || !events[0].Online {
		t.Fatalf("unexpected event: %+v", events[0])
	}
}

func TestICalRRuleExdateOverrideAndCap(t *testing.T) {
	raw := "BEGIN:VCALENDAR\r\n" +
		"BEGIN:VEVENT\r\nUID:rec-1\r\nSUMMARY:Standup\r\n" +
		"DTSTART:20260105T080000Z\r\nDTEND:20260105T083000Z\r\n" +
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE;COUNT=6\r\n" +
		"EXDATE:20260107T080000Z\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:rec-1\r\nRECURRENCE-ID:20260112T080000Z\r\n" +
		"SUMMARY:Standup Moved\r\nDTSTART:20260112T090000Z\r\nDTEND:20260112T093000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	cal := caldavCalendar{ID: "work", Name: "Work"}
	events, _, err := parseICalToSourceEvents(raw, cal, nil, time.UTC,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("parseICalToSourceEvents: %v", err)
	}
	if len(events) != 5 {
		t.Fatalf("got %d events, want 5: %+v", len(events), events)
	}
	if events[1].Subject != "Standup Moved" || events[1].Ref != "work::rec-1::20260112T080000Z" ||
		events[1].SeriesRef != "work::rec-1" || events[1].Type != "occurrence" {
		t.Fatalf("unexpected override occurrence: %+v", events[1])
	}

	dailyLong := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:long\r\nSUMMARY:Daily\r\n" +
		"DTSTART:20260101T080000Z\r\nDTEND:20260101T081500Z\r\nRRULE:FREQ=DAILY\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	capped, _, err := parseICalToSourceEvents(dailyLong, cal, nil, time.UTC,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("capped expansion: %v", err)
	}
	if len(capped) > maxRecurrenceCount {
		t.Fatalf("expected cap at %d, got %d", maxRecurrenceCount, len(capped))
	}

	monthly := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:m1\r\nSUMMARY:Monthly\r\n" +
		"DTSTART:20260102T100000Z\r\nDTEND:20260102T110000Z\r\nRRULE:FREQ=MONTHLY;BYDAY=1FR;COUNT=2\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	mEvents, _, err := parseICalToSourceEvents(monthly, cal, nil, time.UTC,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(mEvents) != 2 || mEvents[1].Start != "2026-02-06T10:00:00Z" {
		t.Fatalf("monthly BYDAY: %+v err=%v", mEvents, err)
	}

	biweekly := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:bw-1\r\nSUMMARY:Biweekly\r\n" +
		"DTSTART:20260107T080000Z\r\nDTEND:20260107T090000Z\r\nRRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE;COUNT=3\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	bwEvents, _, err := parseICalToSourceEvents(biweekly, cal, nil, time.UTC,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(bwEvents) != 3 || bwEvents[0].Start != "2026-01-07T08:00:00Z" ||
		bwEvents[1].Start != "2026-01-19T08:00:00Z" || bwEvents[2].Start != "2026-01-21T08:00:00Z" {
		t.Fatalf("biweekly BYDAY: %+v err=%v", bwEvents, err)
	}
	_ = core.EventNew
}
