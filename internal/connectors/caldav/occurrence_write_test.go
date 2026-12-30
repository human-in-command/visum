package caldav

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	occCalURL     = "https://dav.example.test/calendars/camille/work/"
	occOwner      = "camille.demo@example.test"
	occSecondWeek = "20260112T080000Z"
)

type sentWrite struct {
	method  string
	ifMatch string
	body    string
}

type recordingTape struct {
	tape   *contracttest.Tape
	writes []sentWrite
}

func (r *recordingTape) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method == http.MethodPut || request.Method == http.MethodDelete {
		var body []byte
		if request.Body != nil {
			var err error
			if body, err = io.ReadAll(request.Body); err != nil {
				return nil, err
			}
			request.Body = io.NopCloser(bytes.NewReader(body))
		}
		r.writes = append(r.writes, sentWrite{request.Method, request.Header.Get("If-Match"), string(body)})
	}
	return r.tape.RoundTrip(request)
}

func vcal(events ...[]string) string {
	lines := []string{"BEGIN:VCALENDAR"}
	for _, event := range events {
		lines = append(lines, "BEGIN:VEVENT")
		lines = append(lines, event...)
		lines = append(lines, "END:VEVENT")
	}
	return strings.Join(append(lines, "END:VCALENDAR"), "\r\n") + "\r\n"
}

func parisSeries(extra ...string) []string {
	return append([]string{
		"UID:ev-1", "SUMMARY:Standup",
		"DTSTART;TZID=Europe/Paris:20260105T090000", "DTEND;TZID=Europe/Paris:20260105T093000",
		"RRULE:FREQ=WEEKLY;COUNT=4", "SEQUENCE:2",
		"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:" + occOwner,
	}, extra...)
}

func paris(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	return loc
}

func runOccurrenceWrite(t *testing.T, ics string, write core.CalendarWrite, answers ...contracttest.Exchange) (core.CalendarReceipt, []sentWrite, error) {
	t.Helper()
	exchanges := append([]contracttest.Exchange{discoveryDirectTape(occCalURL, "Work"), sampleReportTape(occCalURL, ics)}, answers...)
	recorder := &recordingTape{tape: contracttest.NewTape(exchanges...)}
	cfg := baseTestSettings(true)
	cfg[settingURL] = occCalURL
	c := openTestConnector(t, cfg, recorder)
	auth, err := contracttest.Authorize(core.PreflightActionAgenda, core.WriteCalendarRef(write.EventRef))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	receipt, err := c.WriteCalendar(context.Background(), auth, write)
	if problems := recorder.tape.Problems(); len(problems) > 0 {
		t.Fatalf("tape problems: %v", problems)
	}
	return receipt, recorder.writes, err
}

func writeAnswer(method string, status int) contracttest.Exchange {
	return contracttest.Exchange{Method: method, URL: occCalURL + "ev-1.ics", Status: status}
}

func wantLines(t *testing.T, ics string, wanted ...string) {
	t.Helper()
	lines := unfoldICal(ics)
	for _, want := range wanted {
		if !slices.Contains(lines, want) {
			t.Fatalf("missing line %q in:\n%s", want, ics)
		}
	}
}

func wantAbsent(t *testing.T, ics string, unwanted ...string) {
	t.Helper()
	for _, text := range unwanted {
		if strings.Contains(ics, text) {
			t.Fatalf("unexpected %q in:\n%s", text, ics)
		}
	}
}

func eventLines(t *testing.T, ics, uid, occID string, loc *time.Location) string {
	t.Helper()
	blocks := splitICalBlocks(ics)
	i := findVEvent(blocks, uid, occID, loc)
	if i < 0 {
		t.Fatalf("no VEVENT for uid=%q occurrence=%q in:\n%s", uid, occID, ics)
	}
	return strings.Join(blocks[i].lines, "\r\n")
}

func TestDeleteOccurrenceAddsExdateInsteadOfDeletingTheSeries(t *testing.T) {
	override := []string{"UID:ev-1", "RECURRENCE-ID:" + occSecondWeek, "SUMMARY:Moved", "DTSTART:20260112T100000Z", "DTEND:20260112T103000Z"}
	otherOverride := []string{"UID:ev-1", "RECURRENCE-ID:20260119T080000Z", "SUMMARY:Kept", "DTSTART:20260119T100000Z", "DTEND:20260119T103000Z"}
	alarm := []string{"BEGIN:VALARM", "ACTION:DISPLAY", "TRIGGER:-PT15M", "END:VALARM"}
	receipt, writes, err := runOccurrenceWrite(t, vcal(parisSeries(alarm...), override, otherOverride),
		core.CalendarWrite{Operation: core.CalendarDelete, EventRef: "work::ev-1::" + occSecondWeek},
		writeAnswer(http.MethodPut, http.StatusNoContent))
	if err != nil || receipt.EventRef != "work::ev-1::"+occSecondWeek {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
	if len(writes) != 1 || writes[0].method != http.MethodPut || writes[0].ifMatch != `"etag-1"` {
		t.Fatalf("unexpected writes: %+v", writes)
	}
	body := writes[0].body
	wantLines(t, body, "EXDATE;TZID=Europe/Paris:20260112T090000", "RRULE:FREQ=WEEKLY;COUNT=4", "SUMMARY:Kept")
	wantAbsent(t, body, "SUMMARY:Moved")
	if strings.Index(body, "EXDATE") > strings.Index(body, "BEGIN:VALARM") {
		t.Fatalf("EXDATE must precede the alarms:\n%s", body)
	}
	events, _, err := parseICalToSourceEvents(body, caldavCalendar{ID: "work"}, nil, time.UTC, time.Time{}, time.Time{})
	if err != nil || len(events) != 3 {
		t.Fatalf("got %d occurrences left, want 3: err=%v", len(events), err)
	}
}

func TestDeleteWholeSeriesStillDeletesTheResource(t *testing.T) {
	_, writes, err := runOccurrenceWrite(t, vcal(parisSeries()),
		core.CalendarWrite{Operation: core.CalendarDelete, EventRef: "work::ev-1"},
		writeAnswer(http.MethodDelete, http.StatusNoContent))
	if err != nil || len(writes) != 1 || writes[0].method != http.MethodDelete || writes[0].ifMatch != `"etag-1"` {
		t.Fatalf("writes=%+v err=%v", writes, err)
	}
}

func TestRemoveOccurrenceFollowsTheMasterDateFormat(t *testing.T) {
	loc := paris(t)
	for name, tc := range map[string]struct {
		start, occID, want string
	}{
		"utc":              {"DTSTART:20260105T080000Z", occSecondWeek, "EXDATE:20260112T080000Z"},
		"all day":          {"DTSTART;VALUE=DATE:20260105", "20260111T230000Z", "EXDATE;VALUE=DATE:20260112"},
		"floating":         {"DTSTART:20260105T090000", occSecondWeek, "EXDATE:20260112T090000"},
		"windows timezone": {"DTSTART;TZID=Romance Standard Time:20260105T090000", occSecondWeek, "EXDATE;TZID=Romance Standard Time:20260112T090000"},
	} {
		t.Run(name, func(t *testing.T) {
			ics := vcal([]string{"UID:ev-1", tc.start, "RRULE:FREQ=WEEKLY;COUNT=4"})
			removal, out := removeOccurrence(ics, "ev-1", tc.occID, contracttest.Now, loc)
			if removal != removeByExdate {
				t.Fatalf("removal = %d", removal)
			}
			wantLines(t, out, tc.want)
		})
	}
}

func TestDeleteDetachedOverrideStaysSafe(t *testing.T) {
	first := []string{"UID:ev-1", "RECURRENCE-ID:" + occSecondWeek, "DTSTART:20260112T100000Z", "DTEND:20260112T103000Z"}
	second := []string{"UID:ev-1", "RECURRENCE-ID:20260119T080000Z", "DTSTART:20260119T100000Z", "DTEND:20260119T103000Z"}
	write := core.CalendarWrite{Operation: core.CalendarDelete, EventRef: "work::ev-1::" + occSecondWeek}

	_, writes, err := runOccurrenceWrite(t, vcal(first), write, writeAnswer(http.MethodDelete, http.StatusNoContent))
	if err != nil || len(writes) != 1 || writes[0].method != http.MethodDelete {
		t.Fatalf("lone override: writes=%+v err=%v", writes, err)
	}
	_, writes, err = runOccurrenceWrite(t, vcal(first, second), write)
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || len(writes) != 0 {
		t.Fatalf("two overrides: writes=%+v err=%v", writes, err)
	}
}

func TestUnknownOccurrenceIsRefusedWithoutAnyWrite(t *testing.T) {
	excluded := vcal(parisSeries("EXDATE;TZID=Europe/Paris:20260112T090000"))
	single := vcal([]string{"UID:ev-1", "DTSTART:20260112T080000Z", "DTEND:20260112T083000Z", "ATTENDEE:mailto:" + occOwner})
	for name, tc := range map[string]struct{ ics, ref string }{
		"excluded":        {excluded, "work::ev-1::" + occSecondWeek},
		"off the series":  {vcal(parisSeries()), "work::ev-1::20260113T080000Z"},
		"after the count": {vcal(parisSeries()), "work::ev-1::20260202T080000Z"},
		"not a series":    {single, "work::ev-1::" + occSecondWeek},
	} {
		for _, write := range []core.CalendarWrite{
			{Operation: core.CalendarDelete},
			{Operation: core.CalendarModify, Fields: core.CalendarFields{Subject: strPtr("New")}},
			{Operation: core.CalendarReply, Answer: core.CalendarAnswerAccept},
		} {
			t.Run(name+" "+write.Operation, func(t *testing.T) {
				write.EventRef = tc.ref
				_, writes, err := runOccurrenceWrite(t, tc.ics, write)
				var ce *core.ConnectorError
				if !errors.As(err, &ce) || !ce.StaleReference || core.WriteMayHaveLeft(err) || len(writes) != 0 {
					t.Fatalf("writes=%+v err=%v", writes, err)
				}
			})
		}
	}
}

func TestModifyOccurrenceCreatesAnOverride(t *testing.T) {
	receipt, writes, err := runOccurrenceWrite(t, vcal(parisSeries("EXDATE;TZID=Europe/Paris:20260119T090000")),
		core.CalendarWrite{Operation: core.CalendarModify, EventRef: "work::ev-1::" + occSecondWeek,
			Fields: core.CalendarFields{Subject: strPtr("Standup in room B")}},
		writeAnswer(http.MethodPut, http.StatusNoContent))
	if err != nil || len(writes) != 1 || receipt.EventRef != "work::ev-1::"+occSecondWeek {
		t.Fatalf("receipt=%+v writes=%+v err=%v", receipt, writes, err)
	}
	master := eventLines(t, writes[0].body, "ev-1", "", time.UTC)
	wantLines(t, master, "SUMMARY:Standup", "SEQUENCE:2", "RRULE:FREQ=WEEKLY;COUNT=4")
	override := eventLines(t, writes[0].body, "ev-1", occSecondWeek, time.UTC)
	wantLines(t, override, "SUMMARY:Standup in room B", "SEQUENCE:3",
		"RECURRENCE-ID;TZID=Europe/Paris:20260112T090000",
		"DTSTART;TZID=Europe/Paris:20260112T090000", "DTEND;TZID=Europe/Paris:20260112T093000")
	wantAbsent(t, override, "RRULE", "EXDATE", "RDATE")
}

func TestReplyToOccurrenceCreatesAnOverrideAndKeepsSequence(t *testing.T) {
	_, writes, err := runOccurrenceWrite(t, vcal(parisSeries()),
		core.CalendarWrite{Operation: core.CalendarReply, EventRef: "work::ev-1::" + occSecondWeek, Answer: core.CalendarAnswerDecline},
		writeAnswer(http.MethodPut, http.StatusNoContent))
	if err != nil || len(writes) != 1 {
		t.Fatalf("writes=%+v err=%v", writes, err)
	}
	wantLines(t, eventLines(t, writes[0].body, "ev-1", "", time.UTC), "ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:"+occOwner)
	wantLines(t, eventLines(t, writes[0].body, "ev-1", occSecondWeek, time.UTC),
		"ATTENDEE;PARTSTAT=DECLINED:mailto:"+occOwner, "SEQUENCE:2")
}

func TestAllDayOccurrenceIsMatchedInTheOwnerTimezone(t *testing.T) {
	loc := paris(t)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	master := []string{"UID:ev-1", "SUMMARY:Off", "DTSTART;VALUE=DATE:20261018", "DTEND;VALUE=DATE:20261019", "RRULE:FREQ=WEEKLY;COUNT=3"}
	override := []string{"UID:ev-1", "RECURRENCE-ID;VALUE=DATE:20261025", "SUMMARY:Old", "DTSTART;VALUE=DATE:20261025", "DTEND;VALUE=DATE:20261026"}
	fields := core.CalendarFields{Subject: strPtr("New")}
	const occID = "20261024T220000Z"
	for name, ics := range map[string]string{"existing": vcal(master, override), "created": vcal(master)} {
		t.Run(name, func(t *testing.T) {
			out, matched, err := mutateVCalendarModify(ics, "ev-1", occID, fields, contracttest.Now, loc, tr)
			if err != nil || !matched || strings.Count(out, "BEGIN:VEVENT") != 2 {
				t.Fatalf("matched=%t err=%v\n%s", matched, err, out)
			}
			wantLines(t, eventLines(t, out, "ev-1", occID, loc), "SUMMARY:New", "RECURRENCE-ID;VALUE=DATE:20261025",
				"DTSTART;VALUE=DATE:20261025", "DTEND;VALUE=DATE:20261026")
			wantAbsent(t, out, "SUMMARY:Old")
		})
	}
}

func twoResourcesTape() contracttest.Exchange {
	resource := func(uid string) string {
		return `<D:response><D:href>` + occCalURL + uid + `.ics</D:href><D:propstat><D:prop><D:getetag>"` + uid + `"</D:getetag><C:calendar-data>` +
			vcal([]string{"UID:" + uid, "SUMMARY:" + uid, "DTSTART:20260115T110000Z", "DTEND:20260115T120000Z"}) +
			`</C:calendar-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
	}
	return xmlEx("REPORT", occCalURL, http.StatusMultiStatus,
		`<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`+resource("event-10")+resource("event-1")+`</D:multistatus>`)
}

func TestUIDLookupIsExact(t *testing.T) {
	cfg := baseTestSettings(true)
	cfg[settingURL] = occCalURL
	reader := openTestConnector(t, cfg, contracttest.NewTape(discoveryDirectTape(occCalURL, "Work"), twoResourcesTape()))
	events, err := reader.ReadEvent(context.Background(), "work::event-1", "*")
	if err != nil || len(events) != 1 || events[0].ICalUID != "event-1" {
		t.Fatalf("ReadEvent: events=%+v err=%v", events, err)
	}

	recorder := &recordingTape{tape: contracttest.NewTape(discoveryDirectTape(occCalURL, "Work"), twoResourcesTape(),
		contracttest.Exchange{Method: http.MethodDelete, URL: occCalURL + "event-1.ics", Status: http.StatusNoContent},
		twoResourcesTape())}
	writer := openTestConnector(t, cfg, recorder)
	remove := func(ref string) error {
		auth, authErr := contracttest.Authorize(core.PreflightActionAgenda, core.WriteCalendarRef(ref))
		if authErr != nil {
			t.Fatalf("Authorize: %v", authErr)
		}
		_, writeErr := writer.WriteCalendar(context.Background(), auth, core.CalendarWrite{Operation: core.CalendarDelete, EventRef: ref})
		return writeErr
	}
	if err := remove("work::event-1"); err != nil || len(recorder.writes) != 1 || recorder.writes[0].ifMatch != `"event-1"` {
		t.Fatalf("delete: writes=%+v err=%v", recorder.writes, err)
	}
	var ce *core.ConnectorError
	if err := remove("work::event"); !errors.As(err, &ce) || !ce.StaleReference || len(recorder.writes) != 1 {
		t.Fatalf("substring only: writes=%+v err=%v", recorder.writes, err)
	}
	if problems := recorder.tape.Problems(); len(problems) > 0 {
		t.Fatalf("tape problems: %v", problems)
	}
}

func TestDecodeEventRefKeepsSeparatorsOfTheUID(t *testing.T) {
	for ref, want := range map[string][3]string{
		"ev-1":                         {"", "ev-1", ""},
		"work::ev-1":                   {"work", "ev-1", ""},
		"work::ev-1::" + occSecondWeek: {"work", "ev-1", occSecondWeek},
		"work::a::b":                   {"work", "a::b", ""},
		"work::a::b::" + occSecondWeek: {"work", "a::b", occSecondWeek},
	} {
		if cal, uid, occ := decodeEventRef(ref); [3]string{cal, uid, occ} != want {
			t.Errorf("decodeEventRef(%q) = %q %q %q, want %q", ref, cal, uid, occ, want)
		}
	}
}

func TestForbiddenSharedCalendarDoesNotStopTheOthers(t *testing.T) {
	homeURL := "https://dav.example.test/calendars/camille/"
	calendar := func(name string) string {
		return `<D:response><D:href>/calendars/camille/` + name + `/</D:href><D:propstat><D:prop><D:displayname>` + name +
			`</D:displayname><D:resourcetype><D:collection/><C:calendar/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
	}
	ics := vcal([]string{"UID:ev-1", "SUMMARY:Planning", "DTSTART:20260115T110000Z", "DTEND:20260115T120000Z"})
	collect := func(status int) (core.Collection, error) {
		exchanges := []contracttest.Exchange{
			xmlEx("PROPFIND", homeURL, http.StatusMultiStatus,
				`<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`+calendar("shared")+calendar("work")+`</D:multistatus>`),
			xmlEx("REPORT", homeURL+"shared/", status, ""),
			sampleReportTape(occCalURL, ics),
		}
		c := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(exchanges...))
		return c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	}
	col, err := collect(http.StatusForbidden)
	if err != nil || len(col.Events) != 1 || len(col.Warnings) != 1 || !strings.Contains(col.Warnings[0], "shared") || col.CalendarRead != nil {
		t.Fatalf("403: collection=%+v err=%v", col, err)
	}
	var ce *core.ConnectorError
	if _, err = collect(http.StatusUnauthorized); !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
		t.Fatalf("401: got %v, want CodeAuthRequired", err)
	}
}

func TestForbiddenWriteDoesNotAskToReconnect(t *testing.T) {
	_, _, err := runOccurrenceWrite(t, vcal(parisSeries()),
		core.CalendarWrite{Operation: core.CalendarModify, EventRef: "work::ev-1", Fields: core.CalendarFields{Subject: strPtr("New")}},
		writeAnswer(http.MethodPut, http.StatusForbidden))
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || ce.Status != http.StatusForbidden || core.WriteMayHaveLeft(err) {
		t.Fatalf("got %v, want a certain CodeExternal 403", err)
	}
}

func TestReplyRefusesWhenTheOwnerIsNotInvited(t *testing.T) {
	ics := vcal([]string{"UID:ev-1", "DTSTART:20260115T110000Z", "DTEND:20260115T120000Z", "SEQUENCE:2",
		"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:alias@example.test"})
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	_, writes, err := runOccurrenceWrite(t, ics,
		core.CalendarWrite{Operation: core.CalendarReply, EventRef: "work::ev-1", Answer: core.CalendarAnswerAccept})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || len(writes) != 0 {
		t.Fatalf("writes=%+v err=%v", writes, err)
	}
	_, matched, err := mutateVCalendarReply(ics, "ev-1", "", "ACCEPTED", []string{occOwner}, contracttest.Now, time.UTC, tr)
	if !errors.As(err, &ce) || matched || ce.Reason != tr.M("msg.caldav.owner_not_invited") {
		t.Fatalf("matched=%t err=%v, want owner_not_invited", matched, err)
	}
}

func TestReplyKeepsSequence(t *testing.T) {
	for name, sequence := range map[string][]string{"present": {"SEQUENCE:2"}, "absent": nil} {
		t.Run(name, func(t *testing.T) {
			event := append([]string{"UID:ev-1", "DTSTART:20260115T110000Z", "DTEND:20260115T120000Z",
				"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:" + occOwner}, sequence...)
			_, writes, err := runOccurrenceWrite(t, vcal(event),
				core.CalendarWrite{Operation: core.CalendarReply, EventRef: "work::ev-1", Answer: core.CalendarAnswerAccept},
				writeAnswer(http.MethodPut, http.StatusNoContent))
			if err != nil || len(writes) != 1 {
				t.Fatalf("writes=%+v err=%v", writes, err)
			}
			wantLines(t, writes[0].body, append([]string{"ATTENDEE;PARTSTAT=ACCEPTED:mailto:" + occOwner}, sequence...)...)
			if strings.Count(writes[0].body, "SEQUENCE") != len(sequence) || strings.Count(writes[0].body, "ATTENDEE") != 1 {
				t.Fatalf("unexpected SEQUENCE or ATTENDEE:\n%s", writes[0].body)
			}
		})
	}
}

func TestModifyDropsDurationAndKeepsTheTimezone(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	fields := core.CalendarFields{Start: strPtr("2026-07-06T08:00:00Z"), End: strPtr("2026-07-06T09:00:00Z")}
	for name, tc := range map[string]struct {
		times []string
		want  []string
	}{
		"duration": {[]string{"DTSTART;TZID=Europe/Paris:20260105T090000", "DURATION:PT30M"},
			[]string{"DTSTART;TZID=Europe/Paris:20260706T100000", "DTEND;TZID=Europe/Paris:20260706T110000"}},
		"two timezones": {[]string{"DTSTART;TZID=Europe/Paris:20260105T090000", "DTEND;TZID=America/New_York:20260105T040000"},
			[]string{"DTSTART;TZID=Europe/Paris:20260706T100000", "DTEND;TZID=America/New_York:20260706T050000"}},
		"unknown timezone": {[]string{"DTSTART;TZID=Nowhere/Town:20260105T090000", "DTEND;TZID=Nowhere/Town:20260105T093000"},
			[]string{"DTSTART:20260706T080000Z", "DTEND:20260706T090000Z"}},
		"utc": {[]string{"DTSTART:20260105T080000Z", "DTEND:20260105T083000Z"},
			[]string{"DTSTART:20260706T080000Z", "DTEND:20260706T090000Z"}},
	} {
		t.Run(name, func(t *testing.T) {
			ics := vcal(append([]string{"UID:ev-1", "SEQUENCE:2"}, tc.times...))
			out, matched, err := mutateVCalendarModify(ics, "ev-1", "", fields, contracttest.Now, time.UTC, tr)
			if err != nil || !matched {
				t.Fatalf("matched=%t err=%v", matched, err)
			}
			wantLines(t, out, append(tc.want, "SEQUENCE:3")...)
			wantAbsent(t, out, "DURATION")
		})
	}
	onlyTitle, matched, err := mutateVCalendarModify(vcal([]string{"UID:ev-1", "DTSTART:20260105T080000Z", "DURATION:PT30M"}),
		"ev-1", "", core.CalendarFields{Subject: strPtr("New")}, contracttest.Now, time.UTC, tr)
	if err != nil || !matched {
		t.Fatalf("matched=%t err=%v", matched, err)
	}
	wantLines(t, onlyTitle, "DURATION:PT30M")
}

func TestPreviewOccurrenceDeletionIsAnUpdate(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	preview, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarDelete, EventRef: "work::ev-1::" + occSecondWeek}, time.UTC, tr)
	if err != nil || preview.Method != http.MethodPut {
		t.Fatalf("got %+v err=%v", preview, err)
	}
}
