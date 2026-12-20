// Google Calendar reads and calendar filtering (ported from `assistant/connecteurs/gmail/agenda.py`): listing and
// filtering visible calendars, resolving calendar names/IDs, reading windows, and resolving single events or iCalUID
// series.

package gmail

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxCalendarEvents    = 500
	maxCalendarPages     = 10
	calendarListPageSize = "250"
)

var _ core.ConnectorCalendarRead = (*Connector)(nil)

type googleCalendar struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	SummaryOverride string `json:"summaryOverride"`
	Primary         bool   `json:"primary"`
	Hidden          bool   `json:"hidden"`
	Deleted         bool   `json:"deleted"`
}

func encodeEventRef(calID, evID string, primary bool) string {
	if primary || calID == "primary" {
		return evID
	}
	return calID + "::" + evID
}

func decodeEventRef(ref string) (calID, evID string) {
	if strings.Contains(ref, "::") {
		calID, evID, _ = strings.Cut(ref, "::")
		return calID, evID
	}
	return "primary", ref
}

func calendarDisplayName(cal googleCalendar) string {
	return strings.TrimSpace(cmp.Or(cal.SummaryOverride, cal.Summary, cal.ID, "primary"))
}

func filterCalendars(calendars []googleCalendar, filter string) []googleCalendar {
	visible := make([]googleCalendar, 0, len(calendars))
	for _, cal := range calendars {
		if !cal.Hidden && !cal.Deleted && cal.ID != "" {
			visible = append(visible, cal)
		}
	}
	raw := strings.TrimSpace(filter)
	if raw == "" || raw == "*" {
		return visible
	}
	targets := []string{}
	for _, part := range strings.Split(raw, ",") {
		if item := strings.ToLower(strings.TrimSpace(part)); item != "" {
			if item == "*" {
				return visible
			}
			targets = append(targets, item)
		}
	}
	if len(targets) == 0 {
		return visible
	}
	kept := []googleCalendar{}
	for _, cal := range visible {
		if calendarMatches(cal, targets) {
			kept = append(kept, cal)
		}
	}
	return kept
}

func calendarMatches(cal googleCalendar, targets []string) bool {
	candidates := []string{
		strings.ToLower(cal.ID),
		strings.ToLower(calendarDisplayName(cal)),
		strings.ToLower(strings.TrimSpace(cal.Summary)),
	}
	if cal.Primary {
		candidates = append(candidates, "primary")
	}
	for _, name := range candidates {
		if name != "" && slices.Contains(targets, name) {
			return true
		}
	}
	return false
}

func (c *Connector) requireCalendarScope(ctx context.Context) error {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return err
	}
	if !hasCalendarScope(token) {
		return &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.M("msg.gmail_agenda.scope_missing"),
		}
	}
	return nil
}

func (c *Connector) listCalendars(ctx context.Context, filter string) ([]googleCalendar, error) {
	if err := c.requireCalendarScope(ctx); err != nil {
		return nil, err
	}
	var items []googleCalendar
	page := ""
	for range maxCalendarPages {
		params := url.Values{"maxResults": {calendarListPageSize}}
		if page != "" {
			params.Set("pageToken", page)
		}
		var list struct {
			Items         []googleCalendar `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := c.api.getCalendar(ctx, "/users/me/calendarList?"+params.Encode(), &list); err != nil {
			return nil, err
		}
		items = append(items, list.Items...)
		page = list.NextPageToken
		if page == "" {
			break
		}
	}
	return filterCalendars(items, filter), nil
}

func (c *Connector) resolveCalendar(ctx context.Context, target string) (string, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" || strings.EqualFold(trimmed, "primary") {
		return "primary", nil
	}
	calendars, err := c.listCalendars(ctx, "*")
	if err != nil {
		return "", err
	}
	for _, cal := range calendars {
		if cal.ID == trimmed || strings.EqualFold(cal.ID, trimmed) {
			if cal.Primary {
				return "primary", nil
			}
			return cal.ID, nil
		}
	}
	var matches []googleCalendar
	for _, cal := range calendars {
		if strings.EqualFold(calendarDisplayName(cal), trimmed) || strings.EqualFold(strings.TrimSpace(cal.Summary), trimmed) {
			matches = append(matches, cal)
		}
	}
	if len(matches) == 1 {
		if matches[0].Primary {
			return "primary", nil
		}
		return matches[0].ID, nil
	}
	tr := c.environment.Translator
	if len(matches) > 1 {
		ids := make([]string, len(matches))
		for i, cal := range matches {
			ids[i] = cal.ID
		}
		return "", &core.ConnectorError{
			Code: core.CodeExternal,
			Reason: tr.T("msg.gmail_agenda.calendar_ambiguous",
				core.StringParam("name", trimmed),
				core.IntParam("n", int64(len(matches))),
				core.StringParam("ids", strings.Join(ids, ", "))),
		}
	}
	known := formatKnownCalendars(calendars, tr)
	return "", &core.ConnectorError{
		Code: core.CodeExternal,
		Reason: tr.T("msg.gmail_agenda.calendar_not_found",
			core.StringParam("name", trimmed),
			core.StringParam("known", known)),
	}
}

func formatKnownCalendars(calendars []googleCalendar, tr *core.Translator) string {
	if len(calendars) == 0 {
		return tr.T("msg.gmail_agenda.none")
	}
	limit := min(len(calendars), 10)
	parts := make([]string, limit)
	for i := range limit {
		id := calendars[i].ID
		if calendars[i].Primary {
			id = "primary"
		}
		parts[i] = fmt.Sprintf("%s (%s)", calendarDisplayName(calendars[i]), id)
	}
	return strings.Join(parts, ", ")
}

// ReadCalendar reads events across the filtered Google calendars within window.
func (c *Connector) ReadCalendar(ctx context.Context, window core.TimeSpan, calendars string) ([]core.SourceEvent, bool, error) {
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, false, err
	}
	events, truncated, warnings, firstErr, failedCount, totalCals := c.collectCalendars(ctx, window, calendars, owner.Addresses)
	if totalCals > 0 && failedCount == totalCals && firstErr != nil {
		return nil, false, firstErr
	}
	_ = warnings
	return events, truncated, nil
}

// ReadEvent reads an event by ref ("id" or "cal_id::ev_id") or falls back to iCalUID search across filtered calendars.
func (c *Connector) ReadEvent(ctx context.Context, ref, calendars string) ([]core.SourceEvent, error) {
	if err := c.requireCalendarScope(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(ref) == "" || strings.Contains(ref, "..") {
		return []core.SourceEvent{}, nil
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	agendas, err := c.listCalendars(ctx, calendars)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]googleCalendar, len(agendas)*2)
	for _, cal := range agendas {
		byID[cal.ID] = cal
		if cal.Primary {
			byID["primary"] = cal
		}
	}
	loc := zone(c.environment.Config)
	calID, evID := decodeEventRef(ref)
	var single googleEvent
	err = c.api.getCalendar(ctx, "/calendars/"+wire.QuotePath(calID)+"/events/"+wire.QuotePath(evID), &single)
	if err == nil {
		cal, ok := byID[calID]
		if !ok {
			cal = googleCalendar{ID: calID, Summary: calID, Primary: calID == "primary"}
		}
		ev, parseErr := parseEvent(single, cal, owner.Addresses, loc)
		if parseErr != nil {
			return nil, parseErr
		}
		return []core.SourceEvent{ev}, nil
	}
	if !hasStatus(err, http.StatusNotFound) || strings.Contains(ref, "::") {
		return nil, err
	}
	return c.searchEventByICalUID(ctx, ref, agendas, owner.Addresses, loc)
}

func (c *Connector) searchEventByICalUID(
	ctx context.Context,
	uid string,
	agendas []googleCalendar,
	ownerAddresses []string,
	loc *time.Location,
) ([]core.SourceEvent, error) {
	found := []core.SourceEvent{}
	for _, cal := range agendas {
		params := url.Values{"iCalUID": {uid}, "singleEvents": {"true"}}
		var list struct {
			Items []googleEvent `json:"items"`
		}
		if err := c.api.getCalendar(ctx, "/calendars/"+wire.QuotePath(cal.ID)+"/events?"+params.Encode(), &list); err != nil {
			if endsPass(ctx, err) {
				return nil, err
			}
			continue
		}
		for _, raw := range list.Items {
			if raw.ID == "" {
				continue
			}
			ev, err := parseEvent(raw, cal, ownerAddresses, loc)
			if err != nil {
				return nil, err
			}
			found = append(found, ev)
		}
	}
	return found, nil
}

func (c *Connector) collectCalendars(
	ctx context.Context,
	window core.TimeSpan,
	filter string,
	ownerAddresses []string,
) (events []core.SourceEvent, truncated bool, warnings []string, firstErr error, failedCount int, totalCals int) {
	agendas, err := c.listCalendars(ctx, filter)
	if err != nil {
		return nil, false, nil, err, 1, 1
	}
	loc := zone(c.environment.Config)
	events = []core.SourceEvent{}
	for _, cal := range agendas {
		calEvents, calTruncated, calErr := c.collectOneCalendar(ctx, cal, window, ownerAddresses, loc, maxCalendarEvents-len(events))
		if calErr != nil {
			if endsPass(ctx, calErr) {
				return nil, false, nil, calErr, 1, len(agendas)
			}
			if firstErr == nil {
				firstErr = calErr
			}
			failedCount++
			warnings = append(warnings, c.environment.Translator.T(
				"msg.gmail_agenda.calendar_unreadable",
				core.StringParam("name", calendarDisplayName(cal)),
				core.StringParam("detail", calErr.Error()),
			))
			continue
		}
		events = append(events, calEvents...)
		if calTruncated || len(events) >= maxCalendarEvents {
			return events, true, warnings, firstErr, failedCount, len(agendas)
		}
	}
	return events, false, warnings, firstErr, failedCount, len(agendas)
}

func (c *Connector) collectOneCalendar(
	ctx context.Context,
	cal googleCalendar,
	window core.TimeSpan,
	ownerAddresses []string,
	loc *time.Location,
	remaining int,
) ([]core.SourceEvent, bool, error) {
	events := []core.SourceEvent{}
	page := ""
	for range maxCalendarPages {
		params := url.Values{
			"timeMin":      {window.Start},
			"timeMax":      {window.End},
			"singleEvents": {"true"},
			"orderBy":      {"startTime"},
			"maxResults":   {calendarListPageSize},
		}
		if page != "" {
			params.Set("pageToken", page)
		}
		var list struct {
			Items         []googleEvent `json:"items"`
			NextPageToken string        `json:"nextPageToken"`
		}
		if err := c.api.getCalendar(ctx, "/calendars/"+wire.QuotePath(cal.ID)+"/events?"+params.Encode(), &list); err != nil {
			return nil, false, err
		}
		for _, raw := range list.Items {
			if raw.ID == "" {
				continue
			}
			ev, err := parseEvent(raw, cal, ownerAddresses, loc)
			if err != nil {
				return nil, false, err
			}
			if ev.Start != "" && ev.End != "" {
				events = append(events, ev)
			}
			if len(events) >= remaining {
				return events, true, nil
			}
		}
		page = list.NextPageToken
		if page == "" {
			break
		}
	}
	return events, false, nil
}
