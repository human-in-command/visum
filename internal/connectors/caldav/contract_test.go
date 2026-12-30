package caldav

import (
	"context"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestTheConnectorKeepsTheContract(t *testing.T) {
	calURL := "https://dav.example.test/calendars/camille/work/"
	ics := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:ev-1\r\nSUMMARY:Planning\r\n" +
		"DTSTART:20260115T110000Z\r\nDTEND:20260115T120000Z\r\n" +
		"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:camille.demo@example.test\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"

	settings := baseTestSettings(true)
	settings[settingURL] = calURL

	createFields := core.CalendarFields{
		Subject: strPtr("Focus Block"),
		Start:   strPtr("2026-01-20T09:00:00Z"),
		End:     strPtr("2026-01-20T10:00:00Z"),
	}
	createUID := newEventUID(contracttest.Now, createFields, false)

	meetingFields := core.CalendarFields{
		Subject: strPtr("Design Review"),
		Start:   strPtr("2026-01-21T14:00:00Z"),
		End:     strPtr("2026-01-21T15:00:00Z"),
		Invitees: []core.CalendarInvitee{
			{Address: "alex@example.test", Role: core.InviteeRequired},
		},
	}
	meetingUID := newEventUID(contracttest.Now, meetingFields, true)

	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       settings,
		Config:         contracttest.NoConfig{},
		SecretSettings: []string{settingPassword},
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) },
			},
			{
				Name: "owner",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Owner(ctx) },
			},
			{
				Name: "collect",
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					sampleReportTape(calURL, ics),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
				},
			},
			{
				Name: "read calendar",
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					sampleReportTape(calURL, ics),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					events, _, err := c.(core.ConnectorCalendarRead).ReadCalendar(ctx,
						core.TimeSpan{Start: "2026-01-15T00:00:00Z", End: "2026-01-16T00:00:00Z"}, "*")
					return events, err
				},
			},
			{
				Name: "read event",
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					sampleReportTape(calURL, ics),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.(core.ConnectorCalendarRead).ReadEvent(ctx, "work::ev-1", "*")
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "reply",
				Action:    core.PreflightActionAgenda,
				TargetRef: core.WriteCalendarRef("work::ev-1"),
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					sampleReportTape(calURL, ics),
					{Method: http.MethodPut, URL: calURL + "ev-1.ics", Status: http.StatusNoContent, Commits: true},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, auth, core.CalendarWrite{
						Operation: core.CalendarReply,
						EventRef:  "work::ev-1",
						Answer:    core.CalendarAnswerAccept,
					})
				},
			},
			{
				Name:      "create",
				Action:    core.PreflightActionAgenda,
				TargetRef: core.WriteCalendarRef(""),
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					{Method: http.MethodPut, URL: calURL + createUID + ".ics", Status: http.StatusCreated, Commits: true},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, auth, core.CalendarWrite{
						Operation: core.CalendarCreate,
						Fields:    createFields,
					})
				},
			},
			{
				Name:      "meeting",
				Action:    core.PreflightActionAgenda,
				TargetRef: core.WriteCalendarRef(""),
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					{Method: http.MethodPut, URL: calURL + meetingUID + ".ics", Status: http.StatusCreated, Commits: true},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, auth, core.CalendarWrite{
						Operation: core.CalendarMeeting,
						Fields:    meetingFields,
					})
				},
			},
			{
				Name:      "modify",
				Action:    core.PreflightActionAgenda,
				TargetRef: core.WriteCalendarRef("work::ev-1"),
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					sampleReportTape(calURL, ics),
					{Method: http.MethodPut, URL: calURL + "ev-1.ics", Status: http.StatusNoContent, Commits: true},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, auth, core.CalendarWrite{
						Operation: core.CalendarModify,
						EventRef:  "work::ev-1",
						Fields:    core.CalendarFields{Subject: strPtr("Planning Updated")},
					})
				},
			},
			{
				Name:      "delete",
				Action:    core.PreflightActionAgenda,
				TargetRef: core.WriteCalendarRef("work::ev-1"),
				Tape: []contracttest.Exchange{
					discoveryDirectTape(calURL, "Work"),
					sampleReportTape(calURL, ics),
					{Method: http.MethodDelete, URL: calURL + "ev-1.ics", Status: http.StatusNoContent, Commits: true},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, auth, core.CalendarWrite{
						Operation: core.CalendarDelete,
						EventRef:  "work::ev-1",
					})
				},
			},
		},
	})
}
