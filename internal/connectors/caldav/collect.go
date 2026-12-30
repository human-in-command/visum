// CalDAV collection, calendar reading, and single-event lookup.
package caldav

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	defaultCalendarDays  = 14
	maxCalendarEvents    = 500
	sectionCalendar      = "agenda"
	cursorCalendar       = "agenda"
	eventSignatureLength = 16

	requiredAttendee = "requis"     //nolint:misspell // stored value, shared with Python
	optionalAttendee = "facultatif" //nolint:misspell // stored value, shared with Python
	resourceAttendee = "ressource"  //nolint:misspell // stored value, shared with Python
)

var icalAnswerMap = map[string]string{
	"ACCEPTED":     "accepted",
	"DECLINED":     "declined",
	"TENTATIVE":    "tentativelyAccepted",
	"NEEDS-ACTION": "notResponded",
}

func (c *Connector) Collect(ctx context.Context, request core.CollectRequest) (core.Collection, error) {
	out := core.Collection{
		Channels: []core.SourceChannel{},
		Messages: []core.SourceMessage{},
		Events:   []core.SourceEvent{},
	}
	out.Cursors = wire.CloneCursors(request.Cursors)
	for k, v := range out.Cursors {
		if len(v) == 0 || string(v) == "null" {
			delete(out.Cursors, k)
		}
	}
	out.Cursors["v"] = json.RawMessage("1")

	switch request.Scope {
	case core.CollectNotes, core.CollectChats:
		return out, nil
	case core.CollectAll, core.CollectWithoutTeams:
	}

	nowTime := c.passNow(request.Now)
	days := request.CalendarDays
	if days <= 0 {
		days = defaultCalendarDays
	}
	window := core.TimeSpan{
		Start: core.ToUTCISO(nowTime.Add(-24 * time.Hour)),
		End:   core.ToUTCISO(nowTime.Add(time.Duration(days) * 24 * time.Hour)),
	}
	filter := cmp.Or(strings.TrimSpace(request.Calendars), c.settings.defaultCalendars, "*")

	events, truncated, warnings, failedCount, totalCals, firstErr := c.collectCalendars(ctx, window, filter, true)
	if endsPass(ctx, firstErr) {
		return core.Collection{}, firstErr
	}
	if firstErr != nil && (totalCals == 0 || failedCount == totalCals) {
		return core.Collection{}, firstErr
	}
	for i := range events {
		events[i].Change = core.EventNew
	}
	out.Events = events
	out.Warnings = append(out.Warnings, warnings...)
	if truncated {
		out.Warnings = append(out.Warnings, c.tr.T(
			"msg.caldav.calendar_truncated",
			core.IntParam("n", int64(len(events))),
		))
	}
	if !truncated && len(out.Warnings) == 0 {
		out.CalendarRead = &window
	}
	if _, hadCursor := request.Cursors[cursorCalendar]; !hadCursor {
		out.InitialSections = append(out.InitialSections, sectionCalendar)
		out.FirstPass = true
	}
	encodedNow, err := json.Marshal(core.ToUTCISO(nowTime))
	if err != nil {
		return core.Collection{}, err
	}
	out.Cursors[cursorCalendar] = encodedNow
	return out, nil
}

func (c *Connector) passNow(rawNow string) time.Time {
	if rawNow != "" {
		if parsed, err := core.ParseUTC(rawNow); err == nil {
			return parsed
		}
	}
	return c.env.Clock.Now()
}

func (c *Connector) ReadCalendar(ctx context.Context, window core.TimeSpan, calendars string) ([]core.SourceEvent, bool, error) {
	filter := cmp.Or(strings.TrimSpace(calendars), c.settings.defaultCalendars, "*")
	events, truncated, _, failedCount, totalCals, firstErr := c.collectCalendars(ctx, window, filter, true)
	if totalCals > 0 && failedCount == totalCals && firstErr != nil {
		return nil, false, firstErr
	}
	if totalCals == 0 && firstErr != nil {
		return nil, false, firstErr
	}
	return events, truncated, nil
}

func (c *Connector) ReadEvent(ctx context.Context, ref, calendars string) ([]core.SourceEvent, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" || strings.Contains(trimmed, "..") {
		return []core.SourceEvent{}, nil
	}
	allCals, err := c.discoverCalendars(ctx, true)
	if err != nil {
		return nil, err
	}
	calID, uid, occID := decodeEventRef(trimmed)
	filter := cmp.Or(strings.TrimSpace(calendars), c.settings.defaultCalendars, "*")
	targets := filterCalDAVCalendars(allCals, filter)
	if calID != "" {
		targets = filterByCalendarID(allCals, calID)
	}
	loc := zone(c.env.Config)
	ownerAddrs := c.ownerAddresses()
	body := reportUIDBody(uid)
	var out []core.SourceEvent
	for _, cal := range targets {
		resources, qErr := c.queryCalendar(ctx, cal, body, true)
		if qErr != nil {
			if isNotFoundErr(qErr) {
				continue
			}
			return nil, qErr
		}
		for _, res := range resources {
			parsed, pErr := parseICalToSourceEvents(res.CalendarData, cal, ownerAddrs, loc, time.Time{}, time.Time{})
			if pErr != nil {
				continue
			}
			for _, ev := range parsed {
				if ev.ICalUID == uid && (occID == "" || ev.Ref == trimmed) {
					out = append(out, ev)
				}
			}
		}
	}
	if out == nil {
		out = []core.SourceEvent{}
	}
	return out, nil
}

func (c *Connector) collectCalendars(
	ctx context.Context,
	window core.TimeSpan,
	filter string,
	readOnly bool,
) (events []core.SourceEvent, truncated bool, warnings []string, failedCount int, totalCals int, firstErr error) {
	winStart, err := core.ParseUTC(window.Start)
	if err != nil {
		return nil, false, nil, 0, 0, &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	}
	winEnd, err := core.ParseUTC(window.End)
	if err != nil {
		return nil, false, nil, 0, 0, &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	}
	allCals, err := c.discoverCalendars(ctx, readOnly)
	if err != nil {
		return nil, false, nil, 0, 0, err
	}
	targets := filterCalDAVCalendars(allCals, filter)
	totalCals = len(targets)
	if totalCals == 0 {
		return []core.SourceEvent{}, false, nil, 0, 0, nil
	}

	loc := zone(c.env.Config)
	ownerAddrs := c.ownerAddresses()
	reportBody := reportTimeRangeBody(winStart.UTC().Format("20060102T150405Z"), winEnd.UTC().Format("20060102T150405Z"))
	events = []core.SourceEvent{}

	for _, cal := range targets {
		resources, qErr := c.queryCalendar(ctx, cal, reportBody, readOnly)
		if qErr != nil {
			if endsPass(ctx, qErr) {
				return nil, false, nil, failedCount, totalCals, qErr
			}
			failedCount++
			if firstErr == nil {
				firstErr = qErr
			}
			warnings = append(warnings, c.tr.T("msg.caldav.calendar_unreadable",
				core.StringParam("name", cal.Name),
				core.StringParam("detail", qErr.Error()),
			))
			continue
		}
		for _, res := range resources {
			parsed, pErr := parseICalToSourceEvents(res.CalendarData, cal, ownerAddrs, loc, winStart, winEnd)
			if pErr != nil {
				continue
			}
			for _, ev := range parsed {
				if len(events) >= maxCalendarEvents {
					return events, true, warnings, failedCount, totalCals, firstErr
				}
				events = append(events, ev)
			}
		}
	}
	return events, truncated, warnings, failedCount, totalCals, firstErr
}

func filterCalDAVCalendars(cals []caldavCalendar, filter string) []caldavCalendar {
	raw := strings.TrimSpace(filter)
	if raw == "" || raw == "*" {
		return slices.Clone(cals)
	}
	var targets []string
	for _, part := range strings.Split(raw, ",") {
		item := strings.ToLower(strings.TrimSpace(part))
		if item == "*" {
			return slices.Clone(cals)
		}
		if item != "" {
			targets = append(targets, item)
		}
	}
	if len(targets) == 0 {
		return slices.Clone(cals)
	}
	var kept []caldavCalendar
	for _, cal := range cals {
		if slices.Contains(targets, strings.ToLower(cal.ID)) ||
			slices.Contains(targets, strings.ToLower(cal.Name)) ||
			slices.Contains(targets, strings.ToLower(cal.URL)) {
			kept = append(kept, cal)
		}
	}
	return kept
}

func filterByCalendarID(cals []caldavCalendar, calID string) []caldavCalendar {
	for _, cal := range cals {
		if cal.ID == calID || strings.EqualFold(cal.ID, calID) {
			return []caldavCalendar{cal}
		}
	}
	return nil
}

func endsPass(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	var ce *core.ConnectorError
	if errors.As(err, &ce) {
		return ce.Code == core.CodeAuthRequired || ce.Code == core.CodeRateLimited
	}
	return false
}

func isNotFoundErr(err error) bool {
	var ce *core.ConnectorError
	return errors.As(err, &ce) && ce.Status == http.StatusNotFound
}

func parseICalToSourceEvents(
	rawICS string,
	cal caldavCalendar,
	ownerAddrs []string,
	loc *time.Location,
	windowStart, windowEnd time.Time,
) ([]core.SourceEvent, error) {
	vevents := parseVEvents(rawICS, loc)
	if len(vevents) == 0 {
		return nil, nil
	}
	var masters []icalVEvent
	overrides := make(map[string]icalVEvent)
	for _, ve := range vevents {
		if ve.Start.IsZero() {
			continue
		}
		if ve.RecurrenceID != nil {
			overrides[ve.UID+"|"+core.ToUTCISO(*ve.RecurrenceID)] = ve
			continue
		}
		masters = append(masters, ve)
	}
	if len(masters) == 0 {
		return emitOverrideEvents(overrides, cal, ownerAddrs, windowStart, windowEnd)
	}
	return emitMasterEvents(masters, overrides, cal, ownerAddrs, windowStart, windowEnd)
}

func emitOverrideEvents(
	overrides map[string]icalVEvent,
	cal caldavCalendar,
	ownerAddrs []string,
	windowStart, windowEnd time.Time,
) ([]core.SourceEvent, error) {
	var out []core.SourceEvent
	for _, ov := range overrides {
		if !inWindow(ov.Start, ov.End, windowStart, windowEnd) {
			continue
		}
		se, err := buildSourceEvent(ov, cal, ownerAddrs, true, *ov.RecurrenceID)
		if err != nil {
			return nil, err
		}
		out = append(out, se)
	}
	return out, nil
}

func emitMasterEvents(
	masters []icalVEvent,
	overrides map[string]icalVEvent,
	cal caldavCalendar,
	ownerAddrs []string,
	windowStart, windowEnd time.Time,
) ([]core.SourceEvent, error) {
	var out []core.SourceEvent
	for _, master := range masters {
		if master.RRule == "" {
			if inWindow(master.Start, master.End, windowStart, windowEnd) {
				se, err := buildSourceEvent(master, cal, ownerAddrs, false, time.Time{})
				if err != nil {
					return nil, err
				}
				out = append(out, se)
			}
			continue
		}
		expanded, err := expandMaster(master, overrides, cal, ownerAddrs, windowStart, windowEnd)
		if err != nil {
			return nil, err
		}
		out = append(out, expanded...)
	}
	return out, nil
}

func inWindow(evStart, evEnd, winStart, winEnd time.Time) bool {
	if winStart.IsZero() && winEnd.IsZero() {
		return true
	}
	if !winEnd.IsZero() && !evStart.Before(winEnd) {
		return false
	}
	if !winStart.IsZero() && evEnd.Before(winStart) {
		return false
	}
	return true
}

func buildSourceEvent(
	ve icalVEvent,
	cal caldavCalendar,
	ownerAddrs []string,
	isOccurrence bool,
	occStart time.Time,
) (core.SourceEvent, error) {
	ref := encodeEventRef(cal.ID, ve.UID)
	seriesRef := ""
	eventType := "singleInstance"
	if isOccurrence {
		ref = encodeOccurrenceRef(cal.ID, ve.UID, occStart)
		seriesRef = encodeEventRef(cal.ID, ve.UID)
		eventType = "occurrence"
	}

	var orgMail, orgName string
	var ownerOrganizes bool
	if ve.Organizer != nil {
		orgMail = ve.Organizer.Mail
		orgName = ve.Organizer.Name
		ownerOrganizes = orgMail != "" && slices.Contains(ownerAddrs, orgMail)
	}

	attendees, ownerAnswer := convertAttendees(ve.Attendees, ownerAddrs, ownerOrganizes)
	subject := strings.TrimSpace(ve.Summary)
	shownAs := "busy"
	if ve.Transp == "TRANSPARENT" {
		shownAs = "free"
	}
	cancelled := ve.Status == "CANCELLED"
	online := isOnlineEvent(ve)
	startISO := core.ToUTCISO(ve.Start)
	endISO := core.ToUTCISO(ve.End)
	modISO := ""
	if !ve.ModifiedAt.IsZero() {
		modISO = core.ToUTCISO(ve.ModifiedAt)
	}

	sig, err := hashEventValues(
		core.StringValue(ref), core.StringValue(subject), textOrNull(startISO), textOrNull(endISO),
		core.BoolValue(cancelled), core.BoolValue(online), textOrNull(orgMail), core.StringValue(cal.ID),
	)
	if err != nil {
		return core.SourceEvent{}, err
	}
	sigAgenda, err := hashCalendarSignature(ownerAnswer, ownerOrganizes, shownAs, ve.AllDay, eventType, cal.ID, cal.Name, attendees)
	if err != nil {
		return core.SourceEvent{}, err
	}

	return core.SourceEvent{
		Ref:               ref,
		ICalUID:           ve.UID,
		SeriesRef:         seriesRef,
		Type:              eventType,
		Subject:           subject,
		Start:             startISO,
		End:               endISO,
		AllDay:            ve.AllDay,
		OrganizerName:     orgName,
		OrganizerMail:     orgMail,
		OwnerOrganizes:    ownerOrganizes,
		OwnerAnswer:       ownerAnswer,
		ShownAs:           shownAs,
		Online:            online,
		Cancelled:         cancelled,
		ModifiedAt:        modISO,
		Signature:         sig,
		CalendarSignature: sigAgenda,
		AgendaID:          cal.ID,
		AgendaName:        cal.Name,
		Attendees:         attendees,
		Change:            core.EventUnchanged,
	}, nil
}

func convertAttendees(raw []icalActor, ownerAddrs []string, ownerOrganizes bool) ([]core.SourceAttendee, string) {
	ownerAnswer := "none"
	if ownerOrganizes {
		ownerAnswer = "organizer"
	}
	attendees := make([]core.SourceAttendee, 0, len(raw))
	for _, att := range raw {
		answer := cmp.Or(icalAnswerMap[att.Part], "none")
		role := requiredAttendee
		switch {
		case att.CUType == "RESOURCE" || att.CUType == "ROOM":
			role = resourceAttendee
		case att.Role == "OPT-PARTICIPANT":
			role = optionalAttendee
		}
		attendees = append(attendees, core.SourceAttendee{
			Name:   att.Name,
			Mail:   att.Mail,
			Answer: answer,
			Role:   role,
		})
		if !ownerOrganizes && att.Mail != "" && slices.Contains(ownerAddrs, att.Mail) {
			ownerAnswer = answer
		}
	}
	return attendees, ownerAnswer
}

func isOnlineEvent(ve icalVEvent) bool {
	if ve.Conference != "" {
		return true
	}
	combined := strings.ToLower(ve.URL + " " + ve.Location + " " + ve.Description)
	for _, marker := range []string{"meet.google.com", "zoom.us", "teams.microsoft.com", "webex.com", "meet.jit.si", "whereby.com"} {
		if strings.Contains(combined, marker) {
			return true
		}
	}
	return false
}
