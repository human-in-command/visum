package caldav

import (
	"net/http"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func strPtr(s string) *string { return &s }

func TestPreviewCalendarRequest(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	createPrev, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields: core.CalendarFields{
			Calendar: strPtr("work"),
			Subject:  strPtr("Focus"),
			Start:    strPtr("2026-01-20T09:00:00Z"),
			End:      strPtr("2026-01-20T10:00:00Z"),
		},
	}, time.UTC, tr)
	if err != nil || createPrev.Method != http.MethodPut || createPrev.Path != "/calendars/work/<uid>.ics" {
		t.Fatalf("got %+v err=%v", createPrev, err)
	}

	replyPrev, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarReply,
		EventRef:  "work::uid-1",
		Answer:    core.CalendarAnswerAccept,
	}, time.UTC, tr)
	if err != nil || replyPrev.Method != http.MethodPut || replyPrev.Path != "/calendars/default/{uid}.ics" {
		t.Fatalf("got %+v err=%v", replyPrev, err)
	}

	delPrev, err := PreviewCalendarRequest(core.CalendarWrite{
		Operation: core.CalendarDelete,
		EventRef:  "work::uid-1",
	}, time.UTC, tr)
	if err != nil || delPrev.Method != http.MethodDelete {
		t.Fatalf("got %+v err=%v", delPrev, err)
	}
}
