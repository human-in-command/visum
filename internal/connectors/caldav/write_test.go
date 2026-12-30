package caldav

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestWriteDisabledWhenNotDirect(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	auth, err := contracttest.Authorize(core.PreflightActionAgenda, core.WriteCalendarRef(""))
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	_, err = c.WriteCalendar(context.Background(), auth, core.CalendarWrite{
		Operation: core.CalendarCreate,
		Fields: core.CalendarFields{
			Subject: strPtr("Focus"),
			Start:   strPtr("2026-01-20T09:00:00Z"),
			End:     strPtr("2026-01-20T10:00:00Z"),
		},
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || core.WriteMayHaveLeft(err) {
		t.Fatalf("got %v, want certain CodeExternal", err)
	}
}

func TestSendChatAndSendOwnerMailAuthorizationAndUnsupported(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(true), contracttest.NewTape())
	_, err := c.SendChat(context.Background(), core.WriteAuthorization{}, core.ChatMessageWrite{ChatRef: "c-1", Body: "hi"})
	var refusal *core.RefusalsError
	if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
		t.Fatalf("SendChat without auth: got %v", err)
	}

	authChat, _ := contracttest.Authorize(core.PreflightActionMessage, "c-1")
	_, err = c.SendChat(context.Background(), authChat, core.ChatMessageWrite{ChatRef: "c-1", Body: "hi"})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("SendChat with auth: got %v", err)
	}

	_, err = c.SendOwnerMail(context.Background(), core.WriteAuthorization{}, core.OwnerMailWrite{Subject: "s", Text: "b"})
	if !errors.As(err, &refusal) || refusal.Exit() != core.ExitGuardrail {
		t.Fatalf("SendOwnerMail without auth: got %v", err)
	}

	authMail, _ := contracttest.Authorize(core.PreflightActionMail, core.WriteOwnerMailRef)
	_, err = c.SendOwnerMail(context.Background(), authMail, core.OwnerMailWrite{Subject: "s", Text: "b"})
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
		t.Fatalf("SendOwnerMail with auth: got %v", err)
	}
}

func TestWritePreconditionFailedIsStaleAndCertain(t *testing.T) {
	calURL := "https://dav.example.test/calendars/camille/work/"
	ics := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ev-1\r\nSUMMARY:Sync\r\n" +
		"DTSTART:20260115T110000Z\r\nDTEND:20260115T120000Z\r\nSEQUENCE:2\r\n" +
		"X-CUSTOM:keep-me\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"

	tape := contracttest.NewTape(
		discoveryDirectTape(calURL, "Work"),
		sampleReportTape(calURL, ics),
		xmlEx("PUT", calURL+"ev-1.ics", http.StatusPreconditionFailed, ""),
	)
	cfg := baseTestSettings(true)
	cfg[settingURL] = calURL
	c := openTestConnector(t, cfg, tape)
	auth, _ := contracttest.Authorize(core.PreflightActionAgenda, core.WriteCalendarRef("work::ev-1"))
	_, err := c.WriteCalendar(context.Background(), auth, core.CalendarWrite{
		Operation: core.CalendarModify,
		EventRef:  "work::ev-1",
		Fields:    core.CalendarFields{Subject: strPtr("Sync Updated")},
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || !ce.StaleReference || core.WriteMayHaveLeft(err) {
		t.Fatalf("got %v, want StaleReference and certain", err)
	}
}

func TestMutatePreservesUnknownPropertiesAndValarm(t *testing.T) {
	ics := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ev-1\r\nSUMMARY:Sync\r\n" +
		"DTSTART:20260115T110000Z\r\nDTEND:20260115T120000Z\r\nSEQUENCE:2\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=4\r\nX-CUSTOM:keep-me\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"

	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("NewTranslator: %v", err)
	}
	out, matched, err := mutateVCalendarModify(ics, "ev-1", "", core.CalendarFields{
		Subject: strPtr("Sync New"),
	}, contracttest.Now, nil, tr)
	if err != nil || !matched {
		t.Fatalf("mutateVCalendarModify: matched=%t err=%v", matched, err)
	}
	for _, want := range []string{"SUMMARY:Sync New", "SEQUENCE:3", "RRULE:FREQ=WEEKLY;COUNT=4", "X-CUSTOM:keep-me", "BEGIN:VALARM", "TRIGGER:-PT15M"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}

	allDayICS := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ad-1\r\nSUMMARY:Off\r\n" +
		"DTSTART;VALUE=DATE:20260120\r\nDTEND;VALUE=DATE:20260121\r\nEND:VEVENT\r\n" +
		"BEGIN:VEVENT\r\nUID:ad-1\r\nRECURRENCE-ID;VALUE=DATE:20260127\r\nSUMMARY:Override\r\n" +
		"DTSTART;VALUE=DATE:20260127\r\nDTEND;VALUE=DATE:20260128\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	outAllDay, matched, err := mutateVCalendarModify(allDayICS, "ad-1", "", core.CalendarFields{
		Start: strPtr("2026-01-22T00:00:00Z"),
	}, contracttest.Now, nil, tr)
	if err != nil || !matched || !strings.Contains(outAllDay, "DTSTART;VALUE=DATE:20260122") || !strings.Contains(outAllDay, "SUMMARY:Override") {
		t.Fatalf("all-day / override preservation failed: err=%v\n%s", err, outAllDay)
	}
}
