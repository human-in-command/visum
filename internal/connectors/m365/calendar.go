// The reads of the calendar (ported from `_collecter_agenda`, `lire_agenda` and `lire_evenement` of
// `assistant/connecteurs/m365/connecteur.py`): the coming days at each pass, a window or one event on demand. Graph has
// one calendar for the account: the calendars a caller names are those of other connectors, and change nothing here.

package m365

import (
	"context"
	"net/http"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultCalendarDays = 14
	maxCollectedPages   = 10 // of a hundred events
	maxWindowPages      = 5
)

var _ core.ConnectorCalendarRead = (*Connector)(nil)

// inUTC asks for the times in UTC, and not in the zone of the mailbox.
func inUTC() http.Header { return http.Header{"Prefer": {`outlook.timezone="UTC"`}} }

// collectCalendar is the section of the calendar. Its cursor is the signature of each event of the window.
func collectCalendar(ctx context.Context, p *pass, found *core.Collection) (bool, error) {
	window, err := calendarWindow(p)
	if err != nil {
		return false, err
	}
	events, truncated, err := p.readEvents(ctx, window, maxCollectedPages)
	if err != nil {
		return false, err
	}
	before, known := cursor[map[string]string](p.request.Cursors, sectionCalendar)
	next := make(map[string]string, len(events))
	for i := range events {
		event := &events[i]
		next[event.Ref] = event.Signature
		switch old, seen := before[event.Ref]; {
		case !seen:
			event.Change = core.EventNew
		case old != event.Signature:
			event.Change = core.EventModified
		}
	}
	found.Events = events
	if truncated {
		part{p, found}.warn("msg.m365_connecteur.calendar_truncated")
	} else {
		found.CalendarRead = &window // only a whole window tells that an event is gone
	}
	return !known, setCursor(found.Cursors, sectionCalendar, next)
}

// calendarWindow goes from midnight today, where the owner is, to midnight so many days later.
func calendarWindow(p *pass) (core.TimeSpan, error) {
	days := p.request.CalendarDays
	if days <= 0 {
		days = defaultCalendarDays
	}
	now := p.request.Now
	if now == "" {
		now = core.ToUTCISO(p.environment.Clock.Now())
	}
	start, end, err := core.DaysWindow(now, days, 0, zone(p.environment.Config))
	if err != nil {
		return core.TimeSpan{}, &core.ConnectorError{Code: core.CodeExternal, Reason: "the instant of the pass could not be read"}
	}
	return core.TimeSpan{Start: start, End: end}, nil
}

// ReadCalendar reads the events of a window.
func (c *Connector) ReadCalendar(ctx context.Context, window core.TimeSpan, _ string) ([]core.SourceEvent, bool, error) {
	return c.readEvents(ctx, window, maxWindowPages)
}

func (c *Connector) readEvents(ctx context.Context, window core.TimeSpan, maxPages int) ([]core.SourceEvent, bool, error) {
	address := "/me/calendarView?startDateTime=" + escapeID(window.Start) + "&endDateTime=" + escapeID(window.End) +
		"&$top=100&$select=" + eventFields
	read, truncated, err := getPages[graphEvent](ctx, c.graph, address, maxPages, inUTC())
	if err != nil {
		return nil, false, err
	}
	events, err := normalizedEvents(read)
	return events, truncated, err
}

// ReadEvent reads an event by its id, and when Graph knows none, by its iCalendar UID.
func (c *Connector) ReadEvent(ctx context.Context, ref, _ string) ([]core.SourceEvent, error) {
	ref = strings.TrimSpace(ref)
	if isBlankID(ref) {
		return []core.SourceEvent{}, nil
	}
	address := "/me/events/" + escapeID(ref) + "?$select=" + eventFields
	var read graphEvent
	err := c.graph.get(ctx, address, inUTC(), &read)
	if hasStatus(err, http.StatusBadRequest, http.StatusNotFound) {
		series, _, err := getPage[graphEvent](ctx, c.graph,
			"/me/events?$filter="+equalFilter("iCalUId", ref)+"&$top=20&$select="+eventFields, inUTC())
		if err != nil {
			return nil, err
		}
		return normalizedEvents(series)
	}
	if err != nil {
		return nil, err
	}
	if read.ID == "" {
		return nil, c.graph.http.UnreadableReply(
			connectors.Request{Method: http.MethodGet, URL: graphRoot + address}, http.StatusOK)
	}
	return normalizedEvents([]graphEvent{read})
}

func normalizedEvents(read []graphEvent) ([]core.SourceEvent, error) {
	events := make([]core.SourceEvent, 0, len(read))
	for _, one := range read {
		event, err := one.event()
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}
