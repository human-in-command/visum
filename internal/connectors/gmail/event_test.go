package gmail

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestParseEventTime(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)

	iso, allDay := parseEventTime(nil, loc)
	if iso != "" || allDay {
		t.Fatalf("nil block: got (%q, %v)", iso, allDay)
	}
	iso, allDay = parseEventTime(&googleEventTime{}, loc)
	if iso != "" || allDay {
		t.Fatalf("empty block: got (%q, %v)", iso, allDay)
	}
	iso, allDay = parseEventTime(&googleEventTime{DateTime: "2026-12-29T12:00:00+02:00"}, loc)
	if iso != "2026-12-29T10:00:00Z" || allDay {
		t.Fatalf("valid DateTime: got (%q, %v)", iso, allDay)
	}
	iso, allDay = parseEventTime(&googleEventTime{DateTime: "not-a-timestamp"}, loc)
	if iso != "" || allDay {
		t.Fatalf("invalid DateTime: got (%q, %v)", iso, allDay)
	}
	iso, allDay = parseEventTime(&googleEventTime{Date: "2026-12-29T09:00:00Z"}, loc)
	if iso != "2026-12-28T22:00:00Z" || !allDay {
		t.Fatalf("long all-day Date: got (%q, %v)", iso, allDay)
	}
	iso, allDay = parseEventTime(&googleEventTime{Date: "bad-date"}, loc)
	if iso != "" || !allDay {
		t.Fatalf("invalid Date: got (%q, %v)", iso, allDay)
	}
}

func TestParseAttendees(t *testing.T) {
	raw := []googleAttendee{
		{Email: " Alice@Example.Test ", DisplayName: "Alice", ResponseStatus: "accepted"},
		{Email: "opt@example.test", ResponseStatus: "tentative", Optional: true},
		{Email: "room@example.test", DisplayName: "Room A", ResponseStatus: "declined", Resource: true, Optional: true},
		{Email: "bob@example.test", ResponseStatus: "needsAction", Self: true},
		{Email: "other@example.test", ResponseStatus: "mystery"},
	}

	attendees, ownerAnswer := parseAttendees(raw, []string{"alice@example.test"}, true)
	if ownerAnswer != "organizer" {
		t.Fatalf("ownerOrganizes should force organizer, got %q", ownerAnswer)
	}
	if len(attendees) != 5 {
		t.Fatalf("got %d attendees, want 5", len(attendees))
	}
	if attendees[0].Mail != "alice@example.test" || attendees[0].Answer != "accepted" || attendees[0].Role != requiredAttendee {
		t.Fatalf("alice: %+v", attendees[0])
	}
	if attendees[1].Name != "opt@example.test" || attendees[1].Answer != "tentativelyAccepted" || attendees[1].Role != optionalAttendee {
		t.Fatalf("opt: %+v", attendees[1])
	}
	if attendees[2].Answer != "declined" || attendees[2].Role != resourceAttendee {
		t.Fatalf("room: %+v", attendees[2])
	}
	if attendees[3].Answer != "notResponded" {
		t.Fatalf("bob: %+v", attendees[3])
	}
	if attendees[4].Answer != "none" {
		t.Fatalf("other: %+v", attendees[4])
	}

	_, ownerBySelf := parseAttendees(raw, nil, false)
	if ownerBySelf != "notResponded" {
		t.Fatalf("owner by self: got %q, want notResponded", ownerBySelf)
	}
	_, ownerByAddr := parseAttendees(raw[:2], []string{"alice@example.test"}, false)
	if ownerByAddr != "accepted" {
		t.Fatalf("owner by address: got %q, want accepted", ownerByAddr)
	}
	_, noOwner := parseAttendees(raw[:1], nil, false)
	if noOwner != "none" {
		t.Fatalf("no owner: got %q, want none", noOwner)
	}
}

func TestHasOnlineMeetingAndTextOrNull(t *testing.T) {
	if !hasOnlineMeeting("https://meet.example.test/abc", nil) {
		t.Fatal("expected hangoutLink to indicate online meeting")
	}
	if !hasOnlineMeeting("", json.RawMessage(`{"conferenceId":"abc-def"}`)) {
		t.Fatal("expected conferenceId JSON to indicate online meeting")
	}
	if hasOnlineMeeting("   ", json.RawMessage(`null`)) {
		t.Fatal("expected blank link and null conferenceData to return false")
	}
	if hasOnlineMeeting("", json.RawMessage(`{}`)) {
		t.Fatal("expected empty conferenceData object to return false")
	}
	if hasOnlineMeeting("", nil) {
		t.Fatal("expected empty inputs to return false")
	}

	if v := textOrNull(""); v.Kind != core.ValueNull {
		t.Fatalf("empty textOrNull: got %+v", v)
	}
	if v := textOrNull("ok"); v.Kind != core.ValueString || v.Text != "ok" {
		t.Fatalf("non-empty textOrNull: got %+v", v)
	}
}

func TestParseEventAndHashCalendarSignature(t *testing.T) {
	loc := time.UTC
	base := googleEvent{
		ID:               "ev-one",
		ICalUID:          "uid-one",
		Summary:          "  Standup  ",
		Status:           "cancelled",
		Transparency:     "transparent",
		Updated:          "2026-12-28T08:30:00Z",
		HangoutLink:      "https://meet.example.test/room",
		RecurringEventID: "series-alpha",
		Start:            &googleEventTime{DateTime: "2026-12-29T09:00:00Z"},
		End:              &googleEventTime{DateTime: "2026-12-29T09:30:00Z"},
		Organizer:        &googleActor{Email: "Lead@Example.Test", DisplayName: "Lead"},
		Attendees:        []googleAttendee{{Email: "me@example.test", ResponseStatus: "accepted"}},
	}
	secondary := googleCalendar{ID: "team@example.test", Summary: "Team"}

	ev, err := parseEvent(base, secondary, []string{"me@example.test"}, loc)
	if err != nil {
		t.Fatalf("parseEvent secondary: %v", err)
	}
	if ev.Subject != "Standup" || ev.ShownAs != "free" || !ev.Cancelled || !ev.Online {
		t.Fatalf("unexpected flags: %+v", ev)
	}
	if ev.Type != "occurrence" || ev.SeriesRef != "series-alpha" || ev.AgendaID != "team@example.test" {
		t.Fatalf("unexpected event metadata: %+v", ev)
	}
	if ev.ModifiedAt != "2026-12-28T08:30:00Z" || ev.OwnerAnswer != "accepted" || ev.OwnerOrganizes {
		t.Fatalf("unexpected timing or owner fields: %+v", ev)
	}
	if len(ev.Signature) != eventSignatureLength || len(ev.CalendarSignature) != eventSignatureLength {
		t.Fatalf("unexpected signature lengths: %q %q", ev.Signature, ev.CalendarSignature)
	}

	plain := base
	plain.Status = "confirmed"
	plain.Transparency = ""
	plain.RecurringEventID = ""
	plain.Updated = "invalid"
	evPlain, err := parseEvent(plain, googleCalendar{ID: "cal-1", Primary: true}, []string{"lead@example.test"}, loc)
	if err != nil {
		t.Fatalf("parseEvent primary: %v", err)
	}
	if evPlain.AgendaID != "primary" || evPlain.ShownAs != "busy" || evPlain.Cancelled || evPlain.Type != "singleInstance" || evPlain.ModifiedAt != "" {
		t.Fatalf("unexpected primary event: %+v", evPlain)
	}
	if !evPlain.OwnerOrganizes || evPlain.OwnerAnswer != "organizer" {
		t.Fatalf("expected owner to organize primary event: %+v", evPlain)
	}
	if evPlain.Signature == ev.Signature || evPlain.CalendarSignature == ev.CalendarSignature {
		t.Fatal("expected signatures to change when event fields change")
	}

	sig1, err := hashCalendarSignature("accepted", false, "busy", false, "singleInstance", "primary", "Main", ev.Attendees)
	if err != nil {
		t.Fatalf("hashCalendarSignature 1: %v", err)
	}
	sig2, err := hashCalendarSignature("accepted", false, "busy", false, "singleInstance", "primary", "Main", ev.Attendees)
	if err != nil {
		t.Fatalf("hashCalendarSignature 2: %v", err)
	}
	sig3, err := hashCalendarSignature("declined", false, "busy", false, "singleInstance", "primary", "Main", ev.Attendees)
	if err != nil {
		t.Fatalf("hashCalendarSignature 3: %v", err)
	}
	if sig1 != sig2 || sig1 == sig3 {
		t.Fatalf("calendar signature determinism/sensitivity failed: %q %q %q", sig1, sig2, sig3)
	}
}
