// CalDAV calendar write operations (create, meeting, modify, reply, delete) and iCalendar builder/mutator.
package caldav

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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
		if parsed, pErr := parseICalToSourceEvents(icsBody, cal, c.ownerAddresses(), loc, time.Time{}, time.Time{}); pErr == nil && len(parsed) > 0 {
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
	updatedICS, err := mutateVCalendarModify(res.CalendarData, uid, occID, fields, c.env.Clock.Now(), loc, c.tr)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	headers := http.Header{}
	if res.ETag != "" {
		headers.Set("If-Match", res.ETag)
	}
	resp, err := c.doDAV(ctx, http.MethodPut, res.URL, "", headers, []byte(updatedICS), "text/calendar; charset=utf-8", false)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     encodeEventRef(cal.ID, uid),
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
	updatedICS, err := mutateVCalendarReply(res.CalendarData, uid, occID, partstat, c.ownerAddresses(), c.settings.ownerEmail, c.env.Clock.Now(), c.tr)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	headers := http.Header{}
	if res.ETag != "" {
		headers.Set("If-Match", res.ETag)
	}
	resp, err := c.doDAV(ctx, http.MethodPut, res.URL, "", headers, []byte(updatedICS), "text/calendar; charset=utf-8", false)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     write.EventRef,
	}, nil
}

func (c *Connector) deleteEvent(ctx context.Context, eventRef string) (core.CalendarReceipt, error) {
	_, res, _, _, err := c.locateEventResource(ctx, eventRef, "")
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	headers := http.Header{}
	if res.ETag != "" {
		headers.Set("If-Match", res.ETag)
	}
	resp, err := c.doDAV(ctx, http.MethodDelete, res.URL, "", headers, nil, "", false)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		EventRef:     eventRef,
	}, nil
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
		if strings.TrimSpace(res.CalendarData) != "" {
			return cal, res, uid, occID, nil
		}
	}
	return caldavCalendar{}, davEventResource{}, "", "", &core.ConnectorError{
		Code:           core.CodeExternal,
		Status:         http.StatusNotFound,
		StaleReference: true,
		Reason:         c.tr.T("msg.caldav.event_not_found", core.StringParam("ref", eventRef)),
	}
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

func mutateVCalendarReply(
	rawICS string,
	uid string,
	occID string,
	partstat string,
	ownerAddrs []string,
	ownerEmail string,
	now time.Time,
	tr *core.Translator,
) (string, error) {
	updates := map[string]string{
		"DTSTAMP": "DTSTAMP:" + now.UTC().Format("20060102T150405Z"),
	}
	updatedOwner := false
	out := rewriteTargetVEvent(rawICS, uid, occID, updates, func(line string, prop icalProp) (string, bool) {
		if prop.Name != "ATTENDEE" {
			return line, false
		}
		actor := parseICalActor(prop)
		if actor.Mail != "" && slices.Contains(ownerAddrs, actor.Mail) {
			updatedOwner = true
			return setAttendeePartstat(line, partstat), true
		}
		return line, false
	})
	if !updatedOwner {
		if ownerEmail == "" {
			return "", &core.ConnectorError{Code: core.CodeExternal, Reason: tr.M("msg.caldav.owner_not_invited")}
		}
		insertLine := fmt.Sprintf("ATTENDEE;PARTSTAT=%s:mailto:%s", partstat, ownerEmail)
		out = insertIntoTargetVEvent(out, uid, occID, insertLine)
	}
	return out, nil
}

func setAttendeePartstat(line, partstat string) string {
	colonIdx := indexOutsideQuotes(line, ':')
	if colonIdx < 0 {
		return line
	}
	left := line[:colonIdx]
	val := line[colonIdx+1:]
	parts := splitOutsideQuotes(left, ';')
	replaced := false
	for i := 1; i < len(parts); i++ {
		k, _, ok := strings.Cut(parts[i], "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "PARTSTAT") {
			parts[i] = "PARTSTAT=" + partstat
			replaced = true
		}
	}
	if !replaced {
		parts = append(parts, "PARTSTAT="+partstat)
	}
	return strings.Join(parts, ";") + ":" + val
}

type eventRewriteState struct {
	seen     map[string]bool
	seqFound bool
	updates  map[string]string
	lineHook func(line string, prop icalProp) (string, bool)
}

func rewriteTargetVEvent(
	rawICS string,
	targetUID string,
	targetOccID string,
	updates map[string]string,
	lineHook func(line string, prop icalProp) (string, bool),
) string {
	lines := unfoldICal(rawICS)
	out := make([]string, 0, len(lines)+len(updates))
	var block []string
	depth := 0
	for _, line := range lines {
		prop, ok := parseICalLine(line)
		if ok && prop.Name == "BEGIN" && strings.EqualFold(prop.Value, "VEVENT") && depth == 0 {
			depth = 1
			block = []string{line}
			continue
		}
		if depth > 0 {
			block = append(block, line)
			if ok && prop.Name == "BEGIN" {
				depth++
			} else if ok && prop.Name == "END" {
				depth--
				if depth == 0 && strings.EqualFold(prop.Value, "VEVENT") {
					out = append(out, processVEventBlock(block, targetUID, targetOccID, updates, lineHook)...)
					block = nil
				}
			}
			continue
		}
		out = append(out, line)
	}
	return strings.Join(append(out, block...), "\r\n") + "\r\n"
}

func processVEventBlock(
	block []string,
	targetUID, targetOccID string,
	updates map[string]string,
	lineHook func(line string, prop icalProp) (string, bool),
) []string {
	if !veventMatchesTarget(block, targetUID, targetOccID) {
		return block
	}
	state := &eventRewriteState{
		seen:     make(map[string]bool, len(updates)),
		updates:  updates,
		lineHook: lineHook,
	}
	out := make([]string, 0, len(block)+len(updates))
	depth := 0
	for _, line := range block {
		prop, ok := parseICalLine(line)
		if !ok {
			out = append(out, line)
			continue
		}
		if prop.Name == "BEGIN" {
			depth++
			out = append(out, line)
			continue
		}
		if prop.Name == "END" {
			depth--
			if depth == 0 && strings.EqualFold(prop.Value, "VEVENT") {
				out = append(out, appendMissingUpdates(line, state)...)
			} else {
				out = append(out, line)
			}
			continue
		}
		if depth == 1 {
			out = append(out, rewriteTopLevelProp(line, prop, state))
		} else {
			out = append(out, line)
		}
	}
	return out
}

func veventMatchesTarget(block []string, targetUID, targetOccID string) bool {
	var uid, occID string
	depth := 0
	for _, line := range block {
		prop, ok := parseICalLine(line)
		if !ok {
			continue
		}
		if prop.Name == "BEGIN" {
			depth++
			continue
		}
		if prop.Name == "END" {
			depth--
			continue
		}
		if depth != 1 {
			continue
		}
		switch prop.Name {
		case "UID":
			uid = strings.TrimSpace(prop.Value)
		case "RECURRENCE-ID":
			if t, _, err := parseICalTime(prop.Value, prop.Params, time.UTC); err == nil {
				occID = t.UTC().Format("20060102T150405Z")
			}
		}
	}
	return uid == targetUID && occID == targetOccID
}

func appendMissingUpdates(endLine string, state *eventRewriteState) []string {
	var extra []string
	for _, k := range slices.Sorted(maps.Keys(state.updates)) {
		if !state.seen[k] {
			extra = append(extra, state.updates[k])
		}
	}
	if !state.seqFound {
		extra = append(extra, "SEQUENCE:1")
	}
	return append(extra, endLine)
}

func rewriteTopLevelProp(line string, prop icalProp, state *eventRewriteState) string {
	if prop.Name == "SEQUENCE" {
		n, _ := strconv.Atoi(strings.TrimSpace(prop.Value))
		state.seqFound = true
		return "SEQUENCE:" + strconv.Itoa(n+1)
	}
	if repl, handled := state.updates[prop.Name]; handled {
		state.seen[prop.Name] = true
		return repl
	}
	if state.lineHook != nil {
		if repl, changed := state.lineHook(line, prop); changed {
			return repl
		}
	}
	return line
}

func insertIntoTargetVEvent(rawICS, targetUID, targetOccID, newLine string) string {
	lines := unfoldICal(rawICS)
	out := make([]string, 0, len(lines)+1)
	var block []string
	depth := 0
	for _, line := range lines {
		prop, ok := parseICalLine(line)
		if ok && prop.Name == "BEGIN" && strings.EqualFold(prop.Value, "VEVENT") && depth == 0 {
			depth = 1
			block = []string{line}
			continue
		}
		if depth > 0 {
			block = append(block, line)
			if ok && prop.Name == "BEGIN" {
				depth++
			} else if ok && prop.Name == "END" {
				depth--
				if depth == 0 && strings.EqualFold(prop.Value, "VEVENT") {
					if veventMatchesTarget(block, targetUID, targetOccID) {
						out = append(out, block[:len(block)-1]...)
						out = append(out, newLine, block[len(block)-1])
					} else {
						out = append(out, block...)
					}
					block = nil
				}
			}
			continue
		}
		out = append(out, line)
	}
	return strings.Join(append(out, block...), "\r\n") + "\r\n"
}
