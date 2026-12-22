package gmail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestCalendarFilterAndRefCodec(t *testing.T) {
	if got := encodeEventRef("camille@example.test", "e1", true); got != "e1" {
		t.Errorf("primary ref: %q", got)
	}
	if got := encodeEventRef("team@example.test", "e1", false); got != "team@example.test::e1" {
		t.Errorf("shared ref: %q", got)
	}
	if cal, ev := decodeEventRef("team@example.test::e1"); cal != "team@example.test" || ev != "e1" {
		t.Errorf("decode shared: %q %q", cal, ev)
	}
	if cal, ev := decodeEventRef("e1"); cal != "primary" || ev != "e1" {
		t.Errorf("decode primary: %q %q", cal, ev)
	}

	cals := []googleCalendar{
		{ID: "camille@example.test", Summary: "Camille", Primary: true},
		{ID: "team@example.test", Summary: "Team", SummaryOverride: "Squad"},
		{ID: "hidden@example.test", Summary: "Hidden", Hidden: true},
		{ID: "deleted@example.test", Summary: "Deleted", Deleted: true},
	}
	if got := filterCalendars(cals, "*"); len(got) != 2 {
		t.Errorf("wildcard filter: got %d", len(got))
	}
	if got := filterCalendars(cals, "primary, squad"); len(got) != 2 {
		t.Errorf("named filter: got %d", len(got))
	}
	if got := filterCalendars(cals, "team@example.test"); len(got) != 1 || got[0].ID != "team@example.test" {
		t.Errorf("id filter: got %+v", got)
	}
}

func TestParseEventNormalizationAndSignatures(t *testing.T) {
	cal := googleCalendar{ID: "camille@example.test", Summary: "Camille", Primary: true}
	raw := googleEvent{
		ID:               "ev-1",
		ICalUID:          "uid-1@example.test",
		RecurringEventID: "series-1",
		Summary:          "  Review ",
		Transparency:     "transparent",
		Updated:          "2026-01-14T12:00:00Z",
		ConferenceData:   json.RawMessage(`{"entryPoints":[]}`),
		Start:            &googleEventTime{DateTime: "2026-01-20T09:00:00+01:00"},
		End:              &googleEventTime{DateTime: "2026-01-20T10:00:00+01:00"},
		Organizer:        &googleActor{Email: "Alex@Example.test", DisplayName: "Alex Sample"},
		Attendees: []googleAttendee{
			{Email: "camille.demo@example.test", DisplayName: "Camille", ResponseStatus: "tentative"},
			{Email: "robin@example.test", Optional: true, ResponseStatus: "accepted"},
			{Email: "room@example.test", Resource: true, ResponseStatus: "needsAction"},
		},
	}
	ev, err := parseEvent(raw, cal, []string{"camille.demo@example.test"}, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Subject != "Review" || ev.Start != "2026-01-20T08:00:00Z" || ev.End != "2026-01-20T09:00:00Z" ||
		ev.AgendaID != "primary" || ev.OwnerAnswer != "tentativelyAccepted" || ev.ShownAs != "free" ||
		ev.Type != "occurrence" || !ev.Online || ev.Change != core.EventUnchanged {
		t.Errorf("unexpected parsed event: %+v", ev)
	}
	if ev.Attendees[0].Role != requiredAttendee || ev.Attendees[1].Role != optionalAttendee ||
		ev.Attendees[2].Role != resourceAttendee || ev.Attendees[2].Answer != "notResponded" {
		t.Errorf("unexpected attendees: %+v", ev.Attendees)
	}

	// Changing organizer response alters CalendarSignature without altering Signature.
	raw2 := raw
	raw2.Attendees = slices.Clone(raw.Attendees)
	raw2.Attendees[0].ResponseStatus = "accepted"
	ev2, _ := parseEvent(raw2, cal, []string{"camille.demo@example.test"}, time.UTC)
	if ev2.Signature != ev.Signature || ev2.CalendarSignature == ev.CalendarSignature {
		t.Errorf("signature separation broken: sig %s/%s calSig %s/%s", ev.Signature, ev2.Signature, ev.CalendarSignature, ev2.CalendarSignature)
	}
}

func TestReadEventICalUIDFallback(t *testing.T) {
	ctx := context.Background()
	tok := stored(time.Hour)
	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"items":[{"id":"camille.demo@example.test","summary":"Camille","primary":true}]}`),
		answer(http.StatusNotFound, `{"error":{"status":"NOT_FOUND"}}`),
		answer(http.StatusOK, `{"items":[{"id":"ev-9","iCalUID":"uid-9@example.test","summary":"Series","start":{"dateTime":"2026-01-20T08:00:00Z"},"end":{"dateTime":"2026-01-20T09:00:00Z"}}]}`),
	}}
	acc := openAccount(t, google, &tok, application())
	events, err := acc.ReadEvent(ctx, "uid-9@example.test", "*")
	if err != nil || len(events) != 1 || events[0].Ref != "ev-9" {
		t.Fatalf("ReadEvent fallback: %+v, %v", events, err)
	}
}

func TestCollectWithoutCalendarScopeWarnsOnceAndPartialCalendarFailure(t *testing.T) {
	ctx := context.Background()
	mailOnly := stored(time.Hour)
	mailOnly.Scope = "https://www.googleapis.com/auth/gmail.readonly"

	google := &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"messages":[]}`),
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"messages":[]}`),
	}}
	acc := openAccount(t, google, &mailOnly, application())
	first, err := acc.Collect(ctx, core.CollectRequest{Scope: core.CollectWithoutTeams})
	if err != nil || len(first.Warnings) != 1 || !strings.Contains(first.Warnings[0], "Google Calendar scope missing") {
		t.Fatalf("first collect without calendar scope: %+v, %v", first, err)
	}
	second, err := acc.Collect(ctx, core.CollectRequest{Cursors: first.Cursors, Scope: core.CollectWithoutTeams})
	if err != nil || len(second.Warnings) != 0 {
		t.Fatalf("second collect should not repeat warning: %+v, %v", second, err)
	}

	// Partial calendar failure: mails succeed, agenda fails -> FailedSections=["agenda"], warning recorded.
	tok := stored(time.Hour)
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"messages":[]}`),
		answer(http.StatusServiceUnavailable, `{"error":{"status":"UNAVAILABLE"}}`),
		answer(http.StatusServiceUnavailable, `{"error":{"status":"UNAVAILABLE"}}`),
		answer(http.StatusServiceUnavailable, `{"error":{"status":"UNAVAILABLE"}}`),
	}}
	acc = openAccount(t, google, &tok, application())
	partial, err := acc.Collect(ctx, core.CollectRequest{
		Cursors: core.ConnectorCursors{cursorSeen: json.RawMessage(`[]`)},
		Scope:   core.CollectWithoutTeams,
	})
	if err != nil || !slices.Equal(partial.FailedSections, []string{sectionCalendar}) || len(partial.Warnings) != 1 {
		t.Fatalf("partial failure mismatch: %+v, %v", partial, err)
	}
}

func TestWriteCalendarGuardsAndNoRetry(t *testing.T) {
	ctx := context.Background()
	authz, err := core.AuthorizeWrite(
		&core.SealedPreflight{
			ID:        1,
			State:     core.PreflightStateConfirmed,
			Action:    core.PreflightActionAgenda,
			ExpiresAt: "2026-01-15T10:00:00Z",
		},
		core.AuthorizedWrite{Subject: "camille.demo@example.test", Action: core.PreflightActionAgenda, TargetRef: core.WriteCalendarRef("")},
		"2026-01-15T09:30:00Z",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Missing calendar scope is refused before any POST leaves.
	mailOnly := stored(time.Hour)
	mailOnly.Scope = "https://www.googleapis.com/auth/gmail.readonly"
	google := &fakeGoogle{}
	acc := openAccount(t, google, &mailOnly, application())
	_, err = acc.WriteCalendar(ctx, authz, core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields:    core.CalendarFields{Subject: given("Focus"), Start: given("2026-01-20T08:00:00Z"), End: given("2026-01-20T09:00:00Z")},
	})
	if fail := failureOf(t, err); fail.Code != core.CodeExternal || len(google.asked) != 0 {
		t.Fatalf("expected scope refusal without HTTP call, got %+v (asked=%d)", fail, len(google.asked))
	}

	// Write 503 is never retried and is reported as write_uncertain.
	tok := stored(time.Hour)
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusServiceUnavailable, `{"error":{"status":"UNAVAILABLE"}}`),
	}}
	acc = openAccount(t, google, &tok, application())
	_, err = acc.WriteCalendar(ctx, authz, core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields:    core.CalendarFields{Subject: given("Focus"), Start: given("2026-01-20T08:00:00Z"), End: given("2026-01-20T09:00:00Z")},
	})
	fail := failureOf(t, err)
	if !core.WriteMayHaveLeft(fail) || fail.Code != core.CodeWriteUncertain || len(google.asked) != 1 {
		t.Fatalf("expected single-attempt write_uncertain, got %+v (asked=%d)", fail, len(google.asked))
	}

	// Ambiguous calendar name resolution refuses before posting.
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"items":[{"id":"c1","summary":"Team"},{"id":"c2","summary":"Team"}]}`),
	}}
	acc = openAccount(t, google, &tok, application())
	_, err = acc.WriteCalendar(ctx, authz, core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields: core.CalendarFields{
			Calendar: given("Team"),
			Subject:  given("Focus"),
			Start:    given("2026-01-20T08:00:00Z"),
			End:      given("2026-01-20T09:00:00Z"),
		},
	})
	if fail := failureOf(t, err); !strings.Contains(fail.Reason, "ambiguous") || len(google.asked) != 1 {
		t.Fatalf("expected ambiguous calendar error, got %+v", fail)
	}

	// Reply with sendAnswer=false sets sendUpdates=none.
	replyAuthz, err := core.AuthorizeWrite(
		&core.SealedPreflight{
			ID:        2,
			State:     core.PreflightStateConfirmed,
			Action:    core.PreflightActionAgenda,
			ExpiresAt: "2026-01-15T10:00:00Z",
		},
		core.AuthorizedWrite{Subject: "camille.demo@example.test", Action: core.PreflightActionAgenda, TargetRef: core.WriteCalendarRef("team@example.test::ev-2")},
		"2026-01-15T09:30:00Z",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	google = &fakeGoogle{answers: []reply{
		answer(http.StatusOK, `{"id":"ev-2","attendees":[{"email":"camille.demo@example.test","responseStatus":"needsAction"}]}`),
		answer(http.StatusOK, `{"emailAddress":"camille.demo@example.test"}`),
		answer(http.StatusOK, `{"sendAs":[]}`),
		answer(http.StatusOK, `{"id":"ev-2"}`),
	}}
	acc = openAccount(t, google, &tok, application())
	if _, err := acc.WriteCalendar(ctx, replyAuthz, core.CalendarWrite{
		Operation:  core.CalendarReply,
		EventRef:   "team@example.test::ev-2",
		Answer:     core.CalendarAnswerAccept,
		SendAnswer: false,
	}); err != nil {
		t.Fatalf("reply without sendUpdates: %v", err)
	}
	q, _ := url.ParseQuery(google.asked[2].query)
	if q.Get("sendUpdates") != "none" {
		t.Errorf("expected sendUpdates=none, got %v", q)
	}
}
