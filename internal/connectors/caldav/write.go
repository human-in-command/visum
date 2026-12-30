// CalDAV calendar write operations (create, meeting, modify, reply, delete) and iCalendar builder/mutator.
package caldav

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

var caldavAnswerMap = map[string]string{
	core.CalendarAnswerAccept:    "ACCEPTED",
	core.CalendarAnswerDecline:   "DECLINED",
	core.CalendarAnswerTentative: "TENTATIVE",
}

func (c *Connector) WriteCalendar(
	ctx context.Context,
	authorization core.WriteAuthorization,
	write core.CalendarWrite,
) (core.CalendarReceipt, error) {
	if err := authorization.Permit(core.PreflightActionAgenda, core.WriteCalendarRef(write.EventRef), c.tr); err != nil {
		return core.CalendarReceipt{}, err
	}
	creates := write.Operation == core.CalendarCreate || write.Operation == core.CalendarMeeting
	if creates != (write.EventRef == "") || (!creates && isInvalidEventRef(write.EventRef)) {
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.caldav.invalid_ref_operation"),
		}
	}
	if !c.settings.directSend {
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.caldav.send_disabled"),
		}
	}

	switch write.Operation {
	case core.CalendarReply:
		return c.replyEvent(ctx, write)
	case core.CalendarCreate:
		return c.createEvent(ctx, write.Fields, false)
	case core.CalendarMeeting:
		return c.createEvent(ctx, write.Fields, true)
	case core.CalendarModify:
		return c.modifyEvent(ctx, write.EventRef, write.Fields)
	case core.CalendarDelete:
		return c.deleteEvent(ctx, write.EventRef)
	default:
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(write.Operation))),
		}
	}
}

func isInvalidEventRef(ref string) bool {
	if strings.TrimSpace(ref) == "" || strings.Contains(ref, "..") {
		return true
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func (c *Connector) resolveWriteCalendar(ctx context.Context, target string) (caldavCalendar, error) {
	cals, err := c.discoverCalendars(ctx, false)
	if err != nil {
		return caldavCalendar{}, certain(err)
	}
	if len(cals) == 0 {
		return caldavCalendar{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.M("msg.caldav.discovery_failed"),
		}
	}
	trimmed := strings.TrimSpace(target)
	if trimmed == "" || strings.EqualFold(trimmed, "primary") {
		return cals[0], nil
	}
	for _, cal := range cals {
		if cal.ID == trimmed || strings.EqualFold(cal.ID, trimmed) {
			return cal, nil
		}
	}
	var matches []caldavCalendar
	for _, cal := range cals {
		if strings.EqualFold(cal.Name, trimmed) {
			matches = append(matches, cal)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		ids := make([]string, len(matches))
		for i, m := range matches {
			ids[i] = m.ID
		}
		return caldavCalendar{}, &core.ConnectorError{
			Code: core.CodeExternal,
			Reason: c.tr.T("msg.caldav.calendar_ambiguous",
				core.StringParam("name", trimmed),
				core.IntParam("n", int64(len(matches))),
				core.StringParam("ids", strings.Join(ids, ", "))),
		}
	}
	return caldavCalendar{}, &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.T("msg.caldav.calendar_not_found", core.StringParam("name", trimmed)),
	}
}

func (c *Connector) createEvent(ctx context.Context, fields core.CalendarFields, isMeeting bool) (core.CalendarReceipt, error) {
	cal, err := c.resolveWriteCalendar(ctx, textOf(fields.Calendar))
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	uid := newEventUID(c.env.Clock.Now(), fields, isMeeting)
	loc := zone(c.env.Config)
	icsBody, err := buildVCalendar(fields, uid, c.settings.ownerEmail, c.env.Clock.Now(), loc, isMeeting, c.tr)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	resourceURL := joinCalendarResourceURL(cal.URL, uid+".ics")
	headers := http.Header{"If-None-Match": {"*"}}
	resp, err := c.doDAV(ctx, http.MethodPut, resourceURL, "", headers, []byte(icsBody), "text/calendar; charset=utf-8", false)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	receipt := core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     encodeEventRef(cal.ID, uid),
	}
	if isMeeting {
		if parsed, _, pErr := parseICalToSourceEvents(icsBody, cal, c.ownerAddresses(), loc, time.Time{}, time.Time{}); pErr == nil && len(parsed) > 0 {
			ev := parsed[0]
			receipt.Event = &ev
		}
	}
	return receipt, nil
}

func (c *Connector) modifyEvent(ctx context.Context, eventRef string, fields core.CalendarFields) (core.CalendarReceipt, error) {
	cal, res, uid, occID, err := c.locateEventResource(ctx, eventRef, textOf(fields.Calendar))
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	loc := zone(c.env.Config)
	updatedICS, matched, err := mutateVCalendarModify(res.CalendarData, uid, occID, fields, c.env.Clock.Now(), loc, c.tr)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	if !matched {
		return core.CalendarReceipt{}, c.eventNotFound(eventRef)
	}
	resp, err := c.putEventResource(ctx, res, updatedICS)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	updatedRef := encodeEventRef(cal.ID, uid)
	if occID != "" {
		updatedRef += "::" + occID
	}
	return core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     updatedRef,
	}, nil
}

func (c *Connector) replyEvent(ctx context.Context, write core.CalendarWrite) (core.CalendarReceipt, error) {
	partstat, ok := caldavAnswerMap[write.Answer]
	if !ok {
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.tr.T("msg.caldav.unknown_answer", core.StringParam("answer", write.Answer)),
		}
	}
	_, res, uid, occID, err := c.locateEventResource(ctx, write.EventRef, textOf(write.Fields.Calendar))
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	updatedICS, matched, err := mutateVCalendarReply(res.CalendarData, uid, occID, partstat, c.ownerAddresses(), c.env.Clock.Now(), zone(c.env.Config), c.tr)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	if !matched {
		return core.CalendarReceipt{}, c.eventNotFound(write.EventRef)
	}
	resp, err := c.putEventResource(ctx, res, updatedICS)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     write.EventRef,
	}, nil
}

func (c *Connector) deleteEvent(ctx context.Context, eventRef string) (core.CalendarReceipt, error) {
	_, res, uid, occID, err := c.locateEventResource(ctx, eventRef, "")
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	removal, updatedICS := removeWholeResource, ""
	if occID != "" {
		removal, updatedICS = removeOccurrence(res.CalendarData, uid, occID, c.env.Clock.Now(), zone(c.env.Config))
	}
	var resp *connectors.Response
	switch removal {
	case removeWholeResource:
		resp, err = c.doDAV(ctx, http.MethodDelete, res.URL, "", ifMatch(res), nil, "", false)
	case removeByExdate:
		resp, err = c.putEventResource(ctx, res, updatedICS)
	case removeUnsupported:
		return core.CalendarReceipt{}, c.unsupported()
	case removeNotFound:
		return core.CalendarReceipt{}, c.eventNotFound(eventRef)
	}
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     eventRef,
	}, nil
}

func ifMatch(res davEventResource) http.Header {
	headers := http.Header{}
	if res.ETag != "" {
		headers.Set("If-Match", res.ETag)
	}
	return headers
}

func (c *Connector) putEventResource(ctx context.Context, res davEventResource, ics string) (*connectors.Response, error) {
	return c.doDAV(ctx, http.MethodPut, res.URL, "", ifMatch(res), []byte(ics), "text/calendar; charset=utf-8", false)
}

func (c *Connector) eventNotFound(eventRef string) error {
	return &core.ConnectorError{
		Code:           core.CodeExternal,
		Status:         http.StatusNotFound,
		StaleReference: true,
		Reason:         c.tr.T("msg.caldav.event_not_found", core.StringParam("ref", eventRef)),
	}
}

func (c *Connector) locateEventResource(ctx context.Context, eventRef, overrideCal string) (caldavCalendar, davEventResource, string, string, error) {
	calID, uid, occID := decodeEventRef(eventRef)
	targetCal := cmp.Or(strings.TrimSpace(overrideCal), calID)
	cal, err := c.resolveWriteCalendar(ctx, targetCal)
	if err != nil {
		return caldavCalendar{}, davEventResource{}, "", "", err
	}
	resources, err := c.queryCalendar(ctx, cal, reportUIDBody(uid), false)
	if err != nil {
		return caldavCalendar{}, davEventResource{}, "", "", certain(err)
	}
	for _, res := range resources {
		if containsEventUID(res.CalendarData, uid, zone(c.env.Config)) {
			return cal, res, uid, occID, nil
		}
	}
	return caldavCalendar{}, davEventResource{}, "", "", c.eventNotFound(eventRef)
}

func joinCalendarResourceURL(calURL, filename string) string {
	escaped := url.PathEscape(filename)
	if strings.HasSuffix(calURL, "/") {
		return calURL + escaped
	}
	return calURL + "/" + escaped
}

func newEventUID(now time.Time, fields core.CalendarFields, isMeeting bool) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s|%s|%t",
		now.UTC().UnixNano(), textOf(fields.Subject), textOf(fields.Start), textOf(fields.End), isMeeting)))
	return fmt.Sprintf("visum-%s-%s", now.UTC().Format("20060102T150405Z"), hex.EncodeToString(sum[:])[:12])
}

func textOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func isSet(p *bool) bool {
	return p != nil && *p
}
