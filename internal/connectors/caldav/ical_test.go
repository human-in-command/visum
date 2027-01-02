package caldav

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

func assertICalLinesFolded(t *testing.T, ics string) {
	t.Helper()
	if !strings.HasSuffix(ics, "\r\n") {
		t.Fatalf("emitted iCalendar missing trailing CRLF: %q", ics)
	}
	physLines := strings.Split(strings.TrimSuffix(ics, "\r\n"), "\r\n")
	for i, line := range physLines {
		if len(line) > 75 {
			t.Errorf("physical line %d exceeds 75 octets (%d bytes): %q", i, len(line), line)
		}
		if !utf8.ValidString(line) {
			t.Errorf("physical line %d is not valid UTF-8: %q", i, line)
		}
	}
}

func TestICalEmitFoldsLinesAt75Octets(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	now := time.Date(2026, 1, 20, 9, 0, 0, 0, time.UTC)
	longASCII := strings.Repeat("Agenda item review ", 12)
	longUTF8 := "Réunion équipe été — 会議の日程調整と確認事項 — " + strings.Repeat("📅é中", 25)
	longLocation := "Bâtiment Étoile, Salle Conférence 402 — 東京都千代田区丸の内一丁目 — 🏢✨"
	longInvitee := "very.long.participant.name.for.folding.check@sub.department.example.test"

	fields := core.CalendarFields{
		Subject:  strPtr(longUTF8),
		Start:    strPtr("2026-01-20T09:00:00Z"),
		End:      strPtr("2026-01-20T10:00:00Z"),
		Body:     strPtr(longASCII + "\n" + longUTF8),
		Location: strPtr(longLocation),
		Invitees: []core.CalendarInvitee{
			{Address: longInvitee, Role: core.InviteeRequired},
		},
	}

	built, err := buildVCalendar(fields, "uid-fold-1", "organizer.example@example.test", now, time.UTC, true, tr)
	if err != nil {
		t.Fatalf("buildVCalendar: %v", err)
	}
	assertICalLinesFolded(t, built)

	parsed := parseVEvents(built, time.UTC)
	if len(parsed) != 1 {
		t.Fatalf("parseVEvents got %d events, want 1", len(parsed))
	}
	if parsed[0].Summary != longUTF8 {
		t.Fatalf("summary round-trip mismatch:\ngot:  %q\nwant: %q", parsed[0].Summary, longUTF8)
	}
	if parsed[0].Description != longASCII+"\n"+longUTF8 {
		t.Fatalf("description round-trip mismatch:\ngot:  %q\nwant: %q", parsed[0].Description, longASCII+"\n"+longUTF8)
	}
	if parsed[0].Location != longLocation {
		t.Fatalf("location round-trip mismatch:\ngot:  %q\nwant: %q", parsed[0].Location, longLocation)
	}
	if len(parsed[0].Attendees) != 1 || parsed[0].Attendees[0].Mail != longInvitee {
		t.Fatalf("attendee round-trip mismatch: %+v", parsed[0].Attendees)
	}

	foldedInput := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:ev-fold\r\n" +
		"SUMMARY:Réunion d'équipe pour la préparation budgétaire et l'alignement\r\n" +
		"  technique du trimestre prochain avec 会議 et 📅🚀\r\n" +
		"DESCRIPTION:" + strings.Repeat("abcdef", 10) + "abc\r\n" +
		" " + strings.Repeat("0123456789", 7) + "xyz\r\n" +
		"DTSTART:20260120T090000Z\r\nDTEND:20260120T100000Z\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"

	wantLogical := unfoldICal(foldedInput)
	rewritten := joinICalBlocks(splitICalBlocks(foldedInput))
	assertICalLinesFolded(t, rewritten)
	if gotLogical := unfoldICal(rewritten); !slices.Equal(gotLogical, wantLogical) {
		t.Fatalf("joinICalBlocks round-trip mismatch:\ngot:  %q\nwant: %q", gotLogical, wantLogical)
	}

	modified, matched, err := mutateVCalendarModify(foldedInput, "ev-fold", "", core.CalendarFields{
		Body: strPtr(longUTF8),
	}, now, time.UTC, tr)
	if err != nil || !matched {
		t.Fatalf("mutateVCalendarModify: matched=%t err=%v", matched, err)
	}
	assertICalLinesFolded(t, modified)
	modParsed := parseVEvents(modified, time.UTC)
	if len(modParsed) != 1 || modParsed[0].Description != longUTF8 {
		t.Fatalf("modified description mismatch: %+v", modParsed)
	}
}

func TestFoldICalLine(t *testing.T) {
	cases := []struct {
		name       string
		input      string
		wantChunks int
	}{
		{"empty", "", 1},
		{"short ascii", "SUMMARY:Quick sync", 1},
		{"exact 75 ascii", strings.Repeat("a", 75), 1},
		{"76 ascii", strings.Repeat("a", 76), 2},
		{"149 ascii exact two lines", strings.Repeat("a", 149), 2},
		{"150 ascii three lines", strings.Repeat("a", 150), 3},
		{"200 ascii", "DESCRIPTION:" + strings.Repeat("x", 188), 3},
		{"exact 75 with 2-byte rune at end", strings.Repeat("a", 73) + "é", 1},
		{"2-byte rune straddling 75", strings.Repeat("a", 74) + "éz", 2},
		{"exact 75 with 3-byte cjk at end", strings.Repeat("a", 72) + "中", 1},
		{"3-byte cjk straddling 75 at 73", strings.Repeat("a", 73) + "中z", 2},
		{"3-byte cjk straddling 75 at 74", strings.Repeat("a", 74) + "中z", 2},
		{"exact 75 with 4-byte emoji at end", strings.Repeat("a", 71) + "📅", 1},
		{"4-byte emoji straddling 75 at 72", strings.Repeat("a", 72) + "📅z", 2},
		{"4-byte emoji straddling 75 at 73", strings.Repeat("a", 73) + "📅z", 2},
		{"4-byte emoji straddling 75 at 74", strings.Repeat("a", 74) + "📅z", 2},
		{"2-byte rune straddling continuation 74", strings.Repeat("a", 75) + strings.Repeat("b", 73) + "éz", 3},
		{"3-byte cjk straddling continuation 74", strings.Repeat("a", 75) + strings.Repeat("b", 72) + "中z", 3},
		{"4-byte emoji straddling continuation 74", strings.Repeat("a", 75) + strings.Repeat("b", 71) + "📅z", 3},
		{"many accented french chars", "SUMMARY:" + strings.Repeat("éàçü", 20), 3},
		{"many cjk chars", "SUMMARY:" + strings.Repeat("会議日程", 15), 3},
		{"many 4-byte emoji", "DESCRIPTION:" + strings.Repeat("📅🚀", 25), 3},
		{"space at fold boundary", strings.Repeat("a", 75) + " next", 2},
		{"tab at fold boundary", strings.Repeat("a", 75) + "\tnext", 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			folded := foldICalLine(tc.input)
			if len(tc.input) <= 75 && folded != tc.input {
				t.Fatalf("short line was modified: got %q, want %q", folded, tc.input)
			}
			chunks := strings.Split(folded, "\r\n")
			if len(chunks) != tc.wantChunks {
				t.Fatalf("got %d physical lines, want %d: %q", len(chunks), tc.wantChunks, folded)
			}
			for i, chunk := range chunks {
				if len(chunk) > 75 {
					t.Errorf("chunk %d exceeds 75 octets (%d bytes): %q", i, len(chunk), chunk)
				}
				if !utf8.ValidString(chunk) {
					t.Errorf("chunk %d split a UTF-8 rune: %q", i, chunk)
				}
				if i > 0 && !strings.HasPrefix(chunk, " ") {
					t.Errorf("continuation chunk %d missing leading space: %q", i, chunk)
				}
			}
			if tc.input == "" {
				if folded != "" {
					t.Fatalf("empty input folded to %q", folded)
				}
				return
			}
			unfolded := unfoldICal(folded + "\r\n")
			if !slices.Equal(unfolded, []string{tc.input}) {
				t.Fatalf("unfold round-trip mismatch:\ngot:  %q\nwant: %q", unfolded, []string{tc.input})
			}
		})
	}
}
