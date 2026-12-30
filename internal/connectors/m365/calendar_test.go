package m365

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const calendarNow = "2026-03-27T22:30:00Z"

func calendarOf(start, end string) string {
	return "/me/calendarView?startDateTime=" + start + "&endDateTime=" + end + "&$top=100&$select=" + eventFields
}

func meeting(id, subject string) string {
	return fmt.Sprintf(`{"id":%q,"subject":%q,"start":{"dateTime":"2026-03-28T08:00:00.0000000","timeZone":"UTC"},`+
		`"end":{"dateTime":"2026-03-28T09:00:00.0000000","timeZone":"UTC"}}`, id, subject)
}

// The signatures come from the Python side: a mismatch would show every known event as modified.
func TestReadCalendarFromItsRecording(t *testing.T) {
	token := stored(time.Hour)
	tape := contracttest.NewTape(contracttest.LoadExchanges(t, recorded, "testdata/calendar.json")...)
	events, truncated, err := openAccount(t, tape, &token, nil).ReadCalendar(context.Background(),
		core.TimeSpan{Start: "2026-01-20T00:00:00Z", End: "2026-01-22T00:00:00Z"}, "ignored")
	if err != nil || truncated {
		t.Fatalf("truncated=%t %v", truncated, err)
	}
	for _, problem := range append(tape.Problems(), contracttest.NormalizationProblems(events)...) {
		t.Error(problem)
	}
	want := []core.SourceEvent{
		{Ref: "ev-1=", ICalUID: "uid-1", SeriesRef: "series-1", Type: "occurrence", Subject: "Réunion \"équipe\"\n",
			Start: "2026-01-20T08:00:00Z", End: "2026-01-20T09:00:00Z", OrganizerName: "Alex Sample", OrganizerMail: "Alex@example.com",
			OwnerAnswer: "accepted", ShownAs: "busy", Online: true, ModifiedAt: "2026-01-14T12:00:00Z",
			Signature: "0d493a01a604b229", CalendarSignature: "278cec654c19ab30", Change: core.EventUnchanged,
			Attendees: []core.SourceAttendee{{Name: "Robin Trial", Mail: "robin@example.com", Answer: "accepted", Role: "requis"},
				{Name: "Élodie", Role: "facultatif"}, {Name: "Room 1", Mail: "room@example.com", Answer: "none", Role: "ressource"}}}, //nolint:misspell // stored values, shared with Python
		{Ref: "ev-2", Start: "2026-01-20T23:00:00Z", End: "2026-01-21T23:00:00Z", AllDay: true, Signature: "1f9f0d861d37f571",
			CalendarSignature: "c451f4eb00d1309a", Change: core.EventUnchanged, Attendees: []core.SourceAttendee{}},
	}
	if !reflect.DeepEqual(events, want) {
		t.Errorf("got  %+v\nwant %+v", events, want)
	}
}

func TestAnEventSignatureTellsAnEmptySubjectFromNone(t *testing.T) {
	empty, err := decoded[graphEvent](t, `{"id":"ev-3","subject":""}`).event()
	if err != nil || empty.Signature != "c58c882a6cbe3b80" || empty.CalendarSignature != "46786540949b1df3" {
		t.Errorf("got %+v, %v", empty, err)
	}
	none, err := decoded[graphEvent](t, `{"id":"ev-3"}`).event()
	if err != nil || none.Signature == empty.Signature {
		t.Errorf("got %+v, %v", none, err)
	}
}

func TestAnEventSignatureFollowsWhatCounts(t *testing.T) {
	read := func(change func(*graphEvent)) core.SourceEvent {
		one := decoded[graphEvent](t, meeting("ev-1", "Review"))
		change(&one)
		event, err := one.event()
		if err != nil {
			t.Fatal(err)
		}
		return event
	}
	same := read(func(*graphEvent) {})
	for name, change := range map[string]func(*graphEvent){
		"a move":         func(g *graphEvent) { g.Start.DateTime = "2026-03-28T08:30:00" },
		"a cancellation": func(g *graphEvent) { g.Cancelled = true },
		"an update":      func(g *graphEvent) { g.ModifiedAt = "2026-03-27T08:30:00Z" },
	} {
		if got := read(change); got.Signature == same.Signature || got.CalendarSignature != same.CalendarSignature {
			t.Errorf("%s: %s %s", name, got.Signature, got.CalendarSignature)
		}
	}
	if got := read(func(g *graphEvent) { g.Answer.Response = "declined" }); got.Signature != same.Signature ||
		got.CalendarSignature == same.CalendarSignature {
		t.Errorf("an answer: %s %s", got.Signature, got.CalendarSignature)
	}
	people := func(names ...string) core.SourceEvent {
		return read(func(g *graphEvent) {
			for _, name := range names {
				one := graphAttendee{}
				one.Address.Name = name
				g.Attendees = append(g.Attendees, one)
			}
		})
	}
	if people("A", "B").CalendarSignature != people("B", "A").CalendarSignature {
		t.Error("the order of the attendees counts")
	}
}

func TestTheZoneOfAnEvent(t *testing.T) {
	for win, iana := range windowsToIANA {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("%q -> %q: %v", win, iana, err)
		}
	}
	for win, iana := range windowsZones {
		if got := windowsToIANA[win]; got != iana {
			t.Errorf("windowsToIANA[%q] = %q, want %q", win, got, iana)
		}
	}
	for zone, want := range map[string]string{"": "2026-07-01T10:00:00Z", "UTC": "2026-07-01T10:00:00Z",
		"GMT Standard Time": "2026-07-01T09:00:00Z", "Europe/Paris": "2026-07-01T08:00:00Z",
		"Local": "2026-07-01T10:00:00Z", "Unknown Standard Time": "2026-07-01T10:00:00Z",
		"Coordinated Universal Time":     "2026-07-01T10:00:00Z",
		"Eastern Standard Time":          "2026-07-01T14:00:00Z",
		"Central Standard Time":          "2026-07-01T15:00:00Z",
		"Mountain Standard Time":         "2026-07-01T16:00:00Z",
		"Pacific Standard Time":          "2026-07-01T17:00:00Z",
		"Tokyo Standard Time":            "2026-07-01T01:00:00Z",
		"India Standard Time":            "2026-07-01T04:30:00Z",
		"China Standard Time":            "2026-07-01T02:00:00Z",
		"Central Asia Standard Time":     "2026-07-01T04:00:00Z",
		"AUS Eastern Standard Time":      "2026-07-01T00:00:00Z",
		"E. South America Standard Time": "2026-07-01T13:00:00Z",
		"FLE Standard Time":              "2026-07-01T07:00:00Z"} {
		if got := (graphTime{DateTime: "2026-07-01T10:00:00.0000000", Zone: zone}).utc(); got != want {
			t.Errorf("summer %q: %s, want %s", zone, got, want)
		}
	}
	for zone, want := range map[string]string{
		"GMT Standard Time":              "2026-01-15T10:00:00Z",
		"Eastern Standard Time":          "2026-01-15T15:00:00Z",
		"Pacific Standard Time":          "2026-01-15T18:00:00Z",
		"Tokyo Standard Time":            "2026-01-15T01:00:00Z",
		"India Standard Time":            "2026-01-15T04:30:00Z",
		"China Standard Time":            "2026-01-15T02:00:00Z",
		"Central Asia Standard Time":     "2026-01-15T04:00:00Z",
		"AUS Eastern Standard Time":      "2026-01-14T23:00:00Z",
		"E. South America Standard Time": "2026-01-15T13:00:00Z",
	} {
		if got := (graphTime{DateTime: "2026-01-15T10:00:00.0000000", Zone: zone}).utc(); got != want {
			t.Errorf("winter %q: %s, want %s", zone, got, want)
		}
	}
	if got := (graphTime{DateTime: "soon"}).utc(); got != "" {
		t.Errorf("an unreadable time gives %q", got)
	}
}

func TestAPassTellsWhatChangedInTheCalendar(t *testing.T) {
	window := calendarOf("2026-03-27T00:00:00Z", "2026-04-10T00:00:00Z")
	provider := &teams{answers: map[string]reply{window: list(meeting("ev-1", "Review"), meeting("ev-2", "Lunch"))}}
	first, initial, err := readSection(t, provider, core.CollectRequest{Now: calendarNow}, collectCalendar)
	if err != nil || !initial {
		t.Fatalf("initial=%t %v", initial, err)
	}
	if got := changesOf(first.Events); !slices.Equal(got, []string{"ev-1 nouveau", "ev-2 nouveau"}) {
		t.Errorf("a first pass gives %v", got)
	}
	if first.CalendarRead == nil || *first.CalendarRead != (core.TimeSpan{Start: "2026-03-27T00:00:00Z", End: "2026-04-10T00:00:00Z"}) {
		t.Errorf("the window read is %v", first.CalendarRead)
	}
	for _, one := range provider.asked {
		if strings.Contains(one.address, "calendarView") && one.prefer != `outlook.timezone="UTC"` {
			t.Errorf("the times are asked with %q", one.prefer)
		}
	}

	provider.answers[window] = list(meeting("ev-2", "Lunch"), meeting("ev-1", "Plan"), meeting("ev-3", "Call"))
	second, initial, err := readSection(t, provider, core.CollectRequest{Now: calendarNow, Cursors: first.Cursors}, collectCalendar)
	if err != nil || initial {
		t.Fatalf("initial=%t %v", initial, err)
	}
	if got := changesOf(second.Events); !slices.Equal(got, []string{"ev-2 inchange", "ev-1 modifie", "ev-3 nouveau"}) {
		t.Errorf("the next pass gives %v", got)
	}

	// An empty calendar is a calendar that was read: the next event is a new one, not a first pass.
	provider.answers[window] = list()
	empty, _, err := readSection(t, provider, core.CollectRequest{Now: calendarNow, Cursors: second.Cursors}, collectCalendar)
	if err != nil || string(empty.Cursors[sectionCalendar]) != `{}` || empty.CalendarRead == nil {
		t.Errorf("cursor %s, read %v, %v", empty.Cursors[sectionCalendar], empty.CalendarRead, err)
	}
}

func changesOf(events []core.SourceEvent) []string {
	out := []string{}
	for _, event := range events {
		out = append(out, event.Ref+" "+event.Change)
	}
	return out
}

func TestTheWindowFollowsTheDaysOfTheOwner(t *testing.T) {
	current := &pass{Connector: &Connector{}, request: core.CollectRequest{Now: calendarNow, CalendarDays: 2}}
	current.environment.Config = parisConfig{}
	window, err := calendarWindow(current)
	if want := (core.TimeSpan{Start: "2026-03-26T23:00:00Z", End: "2026-03-28T23:00:00Z"}); err != nil || window != want {
		t.Errorf("got %v, %v", window, err)
	}
	current.request.CalendarDays = 3
	if window, err = calendarWindow(current); err != nil || window.End != "2026-03-29T22:00:00Z" {
		t.Errorf("got %v, %v", window, err)
	}
}

type parisConfig struct{ contracttest.NoConfig }

func (parisConfig) Value(_, _ string) (string, bool) { return "Europe/Paris", true }

func TestACutCalendarSaysSo(t *testing.T) {
	window := calendarOf("2026-03-27T00:00:00Z", "2026-04-10T00:00:00Z")
	endless := answer(http.StatusOK, `{"value":[`+meeting("ev-1", "Review")+`],"@odata.nextLink":"`+graphRoot+window+`"}`)
	provider := &teams{answers: map[string]reply{window: endless}}
	read, _, err := readSection(t, provider, core.CollectRequest{Now: calendarNow}, collectCalendar)
	if err != nil {
		t.Fatal(err)
	}
	expectWarnings(t, read, 1)
	if read.CalendarRead != nil {
		t.Errorf("a cut window is told whole: %v", read.CalendarRead)
	}
	if got := len(provider.addresses()); got != maxCollectedPages {
		t.Errorf("%d pages", got)
	}
	_, truncated, err := openTeams(t, provider).ReadCalendar(context.Background(),
		core.TimeSpan{Start: "2026-03-27T00:00:00Z", End: "2026-04-10T00:00:00Z"}, "")
	if err != nil || !truncated || len(provider.addresses()) != maxCollectedPages+maxWindowPages {
		t.Errorf("truncated=%t, %d pages, %v", truncated, len(provider.addresses()), err)
	}
}

func TestAPassKeepsTheMailsWhenTheCalendarFails(t *testing.T) {
	box := &mailbox{mails: mailNumbers(0, 2), fails: func(path string, _ url.Values) int {
		if path == "/me/calendarView" {
			return http.StatusForbidden
		}
		return 0
	}}
	read, numbers := box.collect(t, cursorsOf(t, `{"agenda":{"ev-1":"known"}}`))
	if len(numbers) != 2 || !slices.Equal(read.FailedSections, []string{sectionCalendar}) ||
		string(read.Cursors[sectionCalendar]) != `{"ev-1":"known"}` || read.CalendarRead != nil {
		t.Errorf("mails %v, failed %v, cursor %s", numbers, read.FailedSections, read.Cursors[sectionCalendar])
	}
	box.fails = nil
	if read, _ = box.collect(t, nil); read.CalendarRead == nil || !slices.Equal(read.InitialSections, []string{sectionMails, sectionCalendar}) {
		t.Errorf("read %v, initial %v", read.CalendarRead, read.InitialSections)
	}
}

func TestReadEvent(t *testing.T) {
	byID := func(ref string) string { return "/me/events/" + ref + "?$select=" + eventFields }
	byUID := func(uid string) string {
		return "/me/events?$filter=iCalUId%20eq%20%27" + uid + "%27&$top=20&$select=" + eventFields
	}
	provider := &teams{answers: map[string]reply{
		byID("ev-1%3D"):    answer(http.StatusOK, meeting("ev-1=", "Review")),
		byID("uid-1"):      answer(http.StatusBadRequest, `{}`),
		byUID("uid-1"):     list(meeting("ev-1", "Review"), meeting("ev-2", "Review")),
		byUID("it%27%27s"): list(meeting("ev-3", "Review")),
		byUID("gone"):      list(),
		byID("refused"):    answer(http.StatusForbidden, `{}`),
		byID("odd"):        answer(http.StatusOK, `{}`),
	}}
	opened := openTeams(t, provider)
	for ref, want := range map[string][]string{" ev-1= ": {"ev-1= inchange"}, "uid-1": {"ev-1 inchange", "ev-2 inchange"},
		"it's": {"ev-3 inchange"}, "gone": {}} {
		events, err := opened.ReadEvent(context.Background(), ref, "")
		if err != nil || !slices.Equal(changesOf(events), want) {
			t.Errorf("%q: %v, %v", ref, changesOf(events), err)
		}
	}
	for ref, status := range map[string]int{"refused": http.StatusForbidden, "odd": http.StatusOK} {
		_, err := opened.ReadEvent(context.Background(), ref, "")
		if failure := failureOf(t, err); failure.Status != status {
			t.Errorf("%s: status %d", ref, failure.Status)
		}
	}
	asked := len(provider.asked)
	for _, ref := range []string{"", " ", ".."} {
		if events, err := opened.ReadEvent(context.Background(), ref, ""); err != nil || len(events) != 0 || len(provider.asked) != asked {
			t.Errorf("%q: %d events, %d requests, %v", ref, len(events), len(provider.asked)-asked, err)
		}
	}
}

func TestAllDayEventInTheMachineZone(t *testing.T) {
	machine := time.Local
	time.Local = time.FixedZone("Local", 3600)
	t.Cleanup(func() { time.Local = machine })
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	connector := &Connector{environment: connectors.Environment{Translator: tr}}
	midnight := time.Date(2026, 1, 15, 0, 0, 0, 0, time.Local)

	t.Setenv("TZ", "Europe/Paris")
	got, err := connector.eventTime(midnight, true)
	if err != nil || got != (graphTime{DateTime: "2026-01-15T00:00:00", Zone: "Romance Standard Time"}) {
		t.Errorf("got %+v, %v", got, err)
	}

	t.Setenv("TZ", "Nowhere")
	if _, err := connector.eventTime(midnight, true); err == nil ||
		!strings.Contains(err.Error(), tr.T("msg.m365_analyse.all_day_no_timezone")) {
		t.Errorf("got %v", err)
	}
}
