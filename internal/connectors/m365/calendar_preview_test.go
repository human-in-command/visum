package m365

import (
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestPreviewCalendarRequest(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	reply, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarReply, Answer: core.CalendarAnswerDecline, Comment: " Busy ", SendAnswer: true,
	}, time.UTC, tr)
	if err != nil {
		t.Fatal(err)
	}
	if reply.Method != "POST" || reply.Path != "/me/events/{id}/decline" {
		t.Fatalf("unexpected reply preview: %+v", reply)
	}
	if _, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarReply, Answer: core.CalendarAnswerDecline, Comment: "Busy", SendAnswer: false,
	}, time.UTC, tr); err == nil {
		t.Fatal("expected comment without send error")
	}
	block, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields: core.CalendarFields{
			Subject: strPtr("Focus"), Start: strPtr("2026-10-22T00:00:00Z"), End: strPtr("2026-10-23T00:00:00Z"),
			AllDay: boolPtr(true), Private: boolPtr(true),
		},
	}, time.UTC, tr)
	if err != nil {
		t.Fatal(err)
	}
	if block.Method != "POST" || block.Path != "/me/events" {
		t.Fatalf("unexpected block preview: %+v", block)
	}
	del, err := PreviewCalendarRequest(core.CalendarWrite{Operation: core.CalendarDelete}, time.UTC, tr)
	if err != nil || del.Method != "DELETE" || del.Body.Kind != core.ValueNull {
		t.Fatalf("unexpected delete preview: %+v %v", del, err)
	}
}
