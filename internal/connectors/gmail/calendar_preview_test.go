package gmail

import (
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func strPtr(s string) *string { return &s }

func TestPreviewCalendarRequest(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	cal := "work@example.com"
	reply, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarReply, Answer: core.CalendarAnswerAccept, SendAnswer: true,
		Fields: core.CalendarFields{Calendar: &cal},
	}, time.UTC, tr)
	if err != nil {
		t.Fatal(err)
	}
	if reply.Method != "PATCH" || reply.Path != "/calendars/work@example.com/events/{id}?sendUpdates=all" {
		t.Fatalf("unexpected reply preview: %+v", reply)
	}
	meeting, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarMeeting,
		Fields: core.CalendarFields{
			Subject: strPtr("Sync"), Start: strPtr("2026-10-22T09:00:00Z"), End: strPtr("2026-10-22T10:00:00Z"),
			Invitees: []core.CalendarInvitee{{Address: "a@example.com", Role: core.InviteeOptional}},
		},
	}, time.UTC, tr)
	if err != nil || meeting.Path != "/calendars/primary/events?sendUpdates=all" {
		t.Fatalf("unexpected meeting preview: %+v %v", meeting, err)
	}
	del, err := PreviewCalendarRequest(core.CalendarWrite{Operation: core.CalendarDelete}, time.UTC, tr)
	if err != nil || del.Method != "DELETE" || del.Body.Kind != core.ValueNull {
		t.Fatalf("unexpected delete preview: %+v %v", del, err)
	}
}
