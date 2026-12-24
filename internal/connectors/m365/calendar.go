// Graph has one calendar per account: a calendar named by a caller changes nothing here.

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
	maxCollectedPages   = 10
	maxWindowPages      = 5
)

var _ core.ConnectorCalendarRead = (*Connector)(nil)

func inUTC() http.Header { return http.Header{"Prefer": {`outlook.timezone="UTC"`}} }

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
