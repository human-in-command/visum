package caldav

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func day(year int, month time.Month, date int) time.Time {
	return time.Date(year, month, date, 0, 0, 0, 0, time.UTC)
}

func utcSeries(start, rrule string, extra ...string) []string {
	return append([]string{"UID:s-1", "SUMMARY:Series", "DTSTART:" + start, "DURATION:PT30M", "RRULE:" + rrule}, extra...)
}

func movedOccurrence(recurrenceID, start string) []string {
	return []string{"UID:s-1", "SUMMARY:Moved", "RECURRENCE-ID:" + recurrenceID, "DTSTART:" + start, "DURATION:PT30M"}
}

func expand(t *testing.T, from, to time.Time, events ...[]string) ([]core.SourceEvent, []string) {
	t.Helper()
	out, warnings, err := parseICalToSourceEvents(vcal(events...), caldavCalendar{ID: "work", Name: "Work"}, nil, time.UTC, from, to)
	if err != nil {
		t.Fatalf("parseICalToSourceEvents: %v", err)
	}
	return out, warnings
}

func startsOf(events []core.SourceEvent) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Start)
	}
	return out
}

func wantStarts(t *testing.T, events []core.SourceEvent, want ...string) {
	t.Helper()
	if got := startsOf(events); !slices.Equal(got, want) {
		t.Fatalf("starts = %v, want %v", got, want)
	}
}

func wantWarnings(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("warnings = %q, want %q", got, want)
	}
}

func TestRRuleRejectsMalformedClauses(t *testing.T) {
	for _, clause := range []string{
		"INTERVAL=", "INTERVAL=0", "INTERVAL=-1", "INTERVAL=1.5", "INTERVAL=+1",
		"COUNT=", "COUNT=0", "COUNT=-1", "COUNT=abc", "COUNT=+1", "COUNT",
		"BYDAY=", "BYDAY=M", "BYDAY=BOGUS", "BYDAY=MO,XX", "BYDAY=MO,",
		"BYDAY=xMO", "BYDAY=0MO", "BYDAY=-54MO", "BYDAY=54TU", "BYDAY=001MO",
		"BYMONTHDAY=", "BYMONTHDAY=1,bad", "BYMONTHDAY=0", "BYMONTHDAY=-32", "BYMONTHDAY=32",
		"BYMONTH=", "BYMONTH=1,", "BYMONTH=bad", "BYMONTH=0", "BYMONTH=13", "BYMONTH=+1", "BYMONTH=001",
		"BYSETPOS=1,bad", "BYSETPOS=367",
		"UNTIL=", "UNTIL=not-a-date", "UNTIL=20260229", "UNTIL=20260131T120000.5Z",
		"FREQ=DAILY", "COUNT=1;count=2",
		"COUNT=3;UNTIL=20260131", "UNTIL=20260131;COUNT=3",
	} {
		if parseRRule("FREQ=YEARLY;" + clause).supported {
			t.Errorf("accepted %q", clause)
		}
	}
}

func TestRRuleAcceptsClauseBoundaries(t *testing.T) {
	for _, raw := range []string{
		"FREQ=DAILY;INTERVAL=1;COUNT=1",
		"FREQ=YEARLY;BYDAY=-53MO,+53TU",
		"FREQ=MONTHLY;BYMONTHDAY=-31,+31",
		"FREQ=YEARLY;BYMONTH=1,12",
		"FREQ=DAILY;UNTIL=20280229",
		"FREQ=DAILY;UNTIL=20260131T120000Z",
	} {
		if !parseRRule(raw).supported {
			t.Errorf("rejected %q", raw)
		}
	}
}

func TestInvalidCountWarnsInsteadOfRepeating(t *testing.T) {
	events, warnings := expand(t, day(2026, 1, 1), day(2026, 1, 5),
		utcSeries("20260101T080000Z", "FREQ=DAILY;COUNT=0"))
	wantStarts(t, events, "2026-01-01T08:00:00Z")
	wantWarnings(t, warnings, "caldav: unsupported recurrence rule on event s-1")
}

func TestRRuleFilters(t *testing.T) {
	for name, tc := range map[string]struct {
		start, rrule string
		from, to     time.Time
		want         []string
	}{
		"last weekday of the month": {"20260130T080000Z", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1", day(2026, 1, 1), day(2026, 6, 1),
			[]string{"2026-01-30T08:00:00Z", "2026-02-27T08:00:00Z", "2026-03-31T08:00:00Z", "2026-04-30T08:00:00Z", "2026-05-29T08:00:00Z"}},
		"first weekday of the month": {"20260101T080000Z", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=1", day(2026, 1, 1), day(2026, 4, 1),
			[]string{"2026-01-01T08:00:00Z", "2026-02-02T08:00:00Z", "2026-03-02T08:00:00Z"}},
		"first and last with a count": {"20260101T080000Z", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=1,-1;COUNT=3", day(2026, 1, 1), day(2026, 6, 1),
			[]string{"2026-01-01T08:00:00Z", "2026-01-30T08:00:00Z", "2026-02-02T08:00:00Z"}},
		"yearly set position": {"20260105T080000Z", "FREQ=YEARLY;BYMONTH=6,1;BYDAY=MO;BYSETPOS=-1", day(2026, 1, 1), day(2028, 1, 1),
			[]string{"2026-06-29T08:00:00Z", "2027-06-28T08:00:00Z"}},
		"daily on weekdays": {"20260108T080000Z", "FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR", day(2026, 1, 8), day(2026, 1, 14),
			[]string{"2026-01-08T08:00:00Z", "2026-01-09T08:00:00Z", "2026-01-12T08:00:00Z", "2026-01-13T08:00:00Z"}},
		"daily on month days of a month": {"20260101T080000Z", "FREQ=DAILY;BYMONTH=2;BYMONTHDAY=1,-1", day(2026, 1, 1), day(2026, 12, 31),
			[]string{"2026-02-01T08:00:00Z", "2026-02-28T08:00:00Z"}},
		"weekly in one month": {"20260119T080000Z", "FREQ=WEEKLY;BYMONTH=1", day(2026, 1, 1), day(2027, 1, 10),
			[]string{"2026-01-19T08:00:00Z", "2026-01-26T08:00:00Z", "2027-01-04T08:00:00Z"}},
		"weekly days cut by the month": {"20260128T080000Z", "FREQ=WEEKLY;BYDAY=WE,SU;BYMONTH=1", day(2026, 1, 1), day(2026, 3, 1),
			[]string{"2026-01-28T08:00:00Z"}},
		"monthly in two months": {"20260115T080000Z", "FREQ=MONTHLY;BYMONTH=1,7", day(2026, 1, 1), day(2027, 2, 1),
			[]string{"2026-01-15T08:00:00Z", "2026-07-15T08:00:00Z", "2027-01-15T08:00:00Z"}},
		"friday the 13th": {"20260213T080000Z", "FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13", day(2026, 1, 1), day(2026, 12, 1),
			[]string{"2026-02-13T08:00:00Z", "2026-03-13T08:00:00Z", "2026-11-13T08:00:00Z"}},
		"twentieth monday of the year": {"20260518T080000Z", "FREQ=YEARLY;BYDAY=20MO", day(2026, 1, 1), day(2028, 1, 1),
			[]string{"2026-05-18T08:00:00Z", "2027-05-17T08:00:00Z"}},
		"never matching": {"20260101T080000Z", "FREQ=MONTHLY;BYMONTH=2;BYMONTHDAY=30", day(2026, 1, 1), day(2026, 6, 1), []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			events, warnings := expand(t, tc.from, tc.to, utcSeries(tc.start, tc.rrule))
			wantStarts(t, events, tc.want...)
			wantWarnings(t, warnings)
		})
	}
}

func TestOldSeriesReachTheWindow(t *testing.T) {
	from, to := day(2026, 1, 14), day(2026, 1, 16)
	for name, tc := range map[string]struct {
		start, rrule string
		want         []string
	}{
		"daily for 6 years":   {"20200101T080000Z", "FREQ=DAILY", []string{"2026-01-14T08:00:00Z", "2026-01-15T08:00:00Z"}},
		"daily for 26 years":  {"20000101T080000Z", "FREQ=DAILY", []string{"2026-01-14T08:00:00Z", "2026-01-15T08:00:00Z"}},
		"daily with a count":  {"20200101T080000Z", "FREQ=DAILY;COUNT=2206", []string{"2026-01-14T08:00:00Z"}},
		"every other week":    {"20000105T080000Z", "FREQ=WEEKLY;INTERVAL=2;BYDAY=WE,TH", []string{"2026-01-14T08:00:00Z", "2026-01-15T08:00:00Z"}},
		"monthly":             {"19900115T080000Z", "FREQ=MONTHLY", []string{"2026-01-15T08:00:00Z"}},
		"yearly":              {"19500115T080000Z", "FREQ=YEARLY", []string{"2026-01-15T08:00:00Z"}},
		"across the midnight": {"20200101T234500Z", "FREQ=DAILY;UNTIL=20260113T234500Z", []string{"2026-01-13T23:45:00Z"}},
	} {
		t.Run(name, func(t *testing.T) {
			events, warnings := expand(t, from, to, utcSeries(tc.start, tc.rrule))
			wantStarts(t, events, tc.want...)
			wantWarnings(t, warnings)
		})
	}
}

func TestLongOccurrenceOverlapsTheWindowStart(t *testing.T) {
	events, warnings := expand(t, day(2026, 1, 14), day(2026, 1, 15),
		[]string{"UID:s-1", "DTSTART:20200101T080000Z", "DURATION:P3D", "RRULE:FREQ=DAILY"})
	wantStarts(t, events, "2026-01-11T08:00:00Z", "2026-01-12T08:00:00Z", "2026-01-13T08:00:00Z", "2026-01-14T08:00:00Z")
	wantWarnings(t, warnings)
}

func TestTruncatedExpansionWarns(t *testing.T) {
	events, warnings := expand(t, day(2026, 1, 1), day(2030, 1, 1), utcSeries("20260101T080000Z", "FREQ=DAILY"))
	if len(events) != maxRecurrenceCount {
		t.Fatalf("got %d events, want %d", len(events), maxRecurrenceCount)
	}
	wantWarnings(t, warnings, "caldav: truncated recurrence expansion on event s-1")

	events, warnings = expand(t, day(2026, 1, 1), day(2030, 1, 1), utcSeries("20260101T080000Z", "FREQ=DAILY;COUNT=500"))
	if len(events) != maxRecurrenceCount {
		t.Fatalf("got %d events, want %d", len(events), maxRecurrenceCount)
	}
	wantWarnings(t, warnings)

	events, warnings = expand(t, day(2026, 1, 1), day(2026, 2, 1), utcSeries("20000101T080000Z", "FREQ=DAILY;COUNT=20000"))
	wantStarts(t, events)
	wantWarnings(t, warnings, "caldav: truncated recurrence expansion on event s-1")
}

func TestUnusedOverridesAreEmitted(t *testing.T) {
	from, to := day(2026, 1, 14), day(2026, 1, 21)
	weekly := utcSeries("20260105T080000Z", "FREQ=WEEKLY")

	events, warnings := expand(t, from, to, weekly,
		movedOccurrence("20260302T080000Z", "20260116T080000Z"),
		movedOccurrence("20260105T080000Z", "20260115T080000Z"),
		movedOccurrence("20260309T080000Z", "20260310T080000Z"))
	wantStarts(t, events, "2026-01-19T08:00:00Z", "2026-01-15T08:00:00Z", "2026-01-16T08:00:00Z")
	wantWarnings(t, warnings)
	if events[2].Ref != "work::s-1::20260302T080000Z" || events[2].Subject != "Moved" || events[2].SeriesRef != "work::s-1" {
		t.Fatalf("unexpected override: %+v", events[2])
	}

	events, _ = expand(t, from, to, weekly, movedOccurrence("20260119T080000Z", "20260216T080000Z"))
	wantStarts(t, events)

	events, _ = expand(t, from, to, utcSeries("20260105T080000Z", "FREQ=WEEKLY", "EXDATE:20260302T080000Z"),
		movedOccurrence("20260302T080000Z", "20260116T080000Z"))
	wantStarts(t, events, "2026-01-19T08:00:00Z")

	events, warnings = expand(t, from, to, utcSeries("20260105T080000Z", "FREQ=YEARLY;BYWEEKNO=3"),
		movedOccurrence("20260112T080000Z", "20260116T080000Z"))
	wantStarts(t, events, "2026-01-16T08:00:00Z")
	wantWarnings(t, warnings, "caldav: unsupported recurrence rule on event s-1")

	events, _ = expand(t, from, to, utcSeries("20260114T080000Z", "FREQ=HOURLY"),
		movedOccurrence("20260114T080000Z", "20260116T080000Z"))
	wantStarts(t, events, "2026-01-16T08:00:00Z")
}

func TestUntilDateEndsInTheEventTimezone(t *testing.T) {
	for name, tc := range map[string]struct {
		zone, until string
		want        []string
	}{
		"east of utc":    {"Asia/Tokyo", "20260115", []string{"2026-01-13T23:00:00Z", "2026-01-14T23:00:00Z"}},
		"west of utc":    {"America/Los_Angeles", "20260115", []string{"2026-01-14T16:00:00Z", "2026-01-15T16:00:00Z"}},
		"floating until": {"Asia/Tokyo", "20260115T080000", []string{"2026-01-13T23:00:00Z", "2026-01-14T23:00:00Z"}},
		"utc until":      {"Asia/Tokyo", "20260114T230000Z", []string{"2026-01-13T23:00:00Z", "2026-01-14T23:00:00Z"}},
	} {
		t.Run(name, func(t *testing.T) {
			events, warnings := expand(t, day(2026, 1, 1), day(2026, 2, 1),
				[]string{"UID:s-1", "DTSTART;TZID=" + tc.zone + ":20260114T080000", "DURATION:PT30M", "RRULE:FREQ=DAILY;UNTIL=" + tc.until})
			wantStarts(t, events, tc.want...)
			wantWarnings(t, warnings)
		})
	}
}

func TestSharedWindowsZonesAndUnknownZones(t *testing.T) {
	from, to := day(2026, 1, 1), day(2026, 2, 1)
	events, warnings := expand(t, from, to, []string{"UID:s-1",
		"DTSTART;TZID=India Standard Time:20260115T090000", "DTEND;TZID=India Standard Time:20260115T100000"})
	wantStarts(t, events, "2026-01-15T03:30:00Z")
	wantWarnings(t, warnings)

	for _, zone := range []string{"Nowhere/Unknown", "Local"} {
		events, warnings = expand(t, from, to, []string{"UID:s-1",
			"DTSTART;TZID=" + zone + ":20260115T090000", "DTEND;TZID=" + zone + ":20260115T100000"})
		wantStarts(t, events, "2026-01-15T09:00:00Z")
		wantWarnings(t, warnings, "caldav: unknown timezone "+zone+" on event s-1")
	}

	_, warnings = expand(t, from, to, []string{"UID:s-1", "DTSTART;VALUE=DATE;TZID=Nowhere/Unknown:20260115"})
	wantWarnings(t, warnings)
}

func openSeriesConnector(t *testing.T, events ...[]string) *Connector {
	t.Helper()
	cfg := baseTestSettings(false)
	cfg[settingURL] = occCalURL
	return openTestConnector(t, cfg, contracttest.NewTape(
		discoveryDirectTape(occCalURL, "Work"), sampleReportTape(occCalURL, vcal(events...))))
}

func TestCollectIsNotCompleteWhenASeriesIsNot(t *testing.T) {
	for name, tc := range map[string]struct {
		event    []string
		warning  string
		complete bool
	}{
		"by week number": {utcSeries("20260115T110000Z", "FREQ=YEARLY;BYWEEKNO=1"), "caldav: unsupported recurrence rule on event s-1", false},
		"hourly":         {utcSeries("20260115T110000Z", "FREQ=HOURLY"), "caldav: unsupported recurrence rule on event s-1", false},
		"truncated":      {utcSeries("20000101T110000Z", "FREQ=DAILY;COUNT=20000"), "caldav: truncated recurrence expansion on event s-1", false},
		"unknown zone": {[]string{"UID:s-1", "DTSTART;TZID=Nowhere/Unknown:20260115T110000", "DURATION:PT30M"},
			"caldav: unknown timezone Nowhere/Unknown on event s-1", false},
		"old daily": {utcSeries("20200101T110000Z", "FREQ=DAILY"), "", true},
	} {
		t.Run(name, func(t *testing.T) {
			col, err := openSeriesConnector(t, tc.event).Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			if (col.CalendarRead != nil) != tc.complete {
				t.Fatalf("CalendarRead = %v, want complete = %t", col.CalendarRead, tc.complete)
			}
			if tc.complete {
				wantWarnings(t, col.Warnings)
				return
			}
			wantWarnings(t, col.Warnings, tc.warning)
		})
	}
}

func TestReadEventFindsADistantOccurrence(t *testing.T) {
	start := time.Date(2020, 1, 1, 8, 0, 0, 0, time.UTC)
	daily := utcSeries("20200101T080000Z", "FREQ=DAILY")
	for _, n := range []int{0, 600, 6000} {
		t.Run(fmt.Sprintf("occurrence %d", n), func(t *testing.T) {
			occurrence := start.AddDate(0, 0, n)
			ref := encodeOccurrenceRef("work", "s-1", occurrence)
			events, err := openSeriesConnector(t, daily).ReadEvent(context.Background(), ref, "*")
			if err != nil || len(events) != 1 || events[0].Ref != ref || events[0].Start != core.ToUTCISO(occurrence) ||
				events[0].End != core.ToUTCISO(occurrence.Add(30*time.Minute)) {
				t.Fatalf("events=%+v err=%v", events, err)
			}
		})
	}
	for name, tc := range map[string]struct {
		ref    string
		events [][]string
		want   []string
	}{
		"moved": {"work::s-1::20210823T080000Z", [][]string{daily, movedOccurrence("20210823T080000Z", "20211224T100000Z")},
			[]string{"2021-12-24T10:00:00Z"}},
		"moved on an unsupported rule": {"work::s-1::20210823T080000Z",
			[][]string{utcSeries("20200101T080000Z", "FREQ=HOURLY"), movedOccurrence("20210823T080000Z", "20211224T100000Z")},
			[]string{"2021-12-24T10:00:00Z"}},
		"excluded":       {"work::s-1::20210823T080000Z", [][]string{utcSeries("20200101T080000Z", "FREQ=DAILY", "EXDATE:20210823T080000Z")}, []string{}},
		"off the series": {"work::s-1::20210823T090000Z", [][]string{daily}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			events, err := openSeriesConnector(t, tc.events...).ReadEvent(context.Background(), tc.ref, "*")
			if err != nil {
				t.Fatalf("ReadEvent: %v", err)
			}
			wantStarts(t, events, tc.want...)
		})
	}
}
