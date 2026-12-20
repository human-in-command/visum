// Guarded Google Calendar writes (ported from `assistant/connecteurs/gmail/agenda.py`): answering invitations,
// creating blocks or meetings, modifying, and deleting events. Every write enforces core.WriteAuthorization first and
// runs at most once without retries.

package gmail

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorCalendarWrite = (*Connector)(nil)

var googleAnswerMap = map[string]string{
	core.CalendarAnswerAccept:    "accepted",
	core.CalendarAnswerDecline:   "declined",
	core.CalendarAnswerTentative: "tentative",
}

// WriteCalendar executes a pre-flight-authorized Google Calendar write once.
func (c *Connector) WriteCalendar(
	ctx context.Context,
	authorization core.WriteAuthorization,
	write core.CalendarWrite,
) (core.CalendarReceipt, error) {
	tr := c.environment.Translator
	if err := authorization.Permit(core.PreflightActionAgenda, core.WriteCalendarRef(write.EventRef), tr); err != nil {
		return core.CalendarReceipt{}, err
	}
	creates := write.Operation == core.CalendarCreate || write.Operation == core.CalendarMeeting
	if creates != (write.EventRef == "") || (!creates && isInvalidEventRef(write.EventRef)) {
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "the calendar operation and the event it is about do not fit: nothing was sent",
		}
	}
	if err := c.requireCalendarScope(ctx); err != nil {
		return core.CalendarReceipt{}, err
	}
	switch write.Operation {
	case core.CalendarReply:
		return c.replyEvent(ctx, write)
	case core.CalendarCreate:
		return c.createEvent(ctx, write.Fields)
	case core.CalendarMeeting:
		return c.createMeeting(ctx, write.Fields)
	case core.CalendarModify:
		return c.modifyEvent(ctx, write.EventRef, write.Fields)
	case core.CalendarDelete:
		return c.deleteEvent(ctx, write.EventRef)
	default:
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(write.Operation))),
		}
	}
}

func (c *Connector) createEvent(ctx context.Context, fields core.CalendarFields) (core.CalendarReceipt, error) {
	calID, err := c.resolveCalendar(ctx, textOf(fields.Calendar))
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	body, err := c.buildCreationBody(fields, true)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	resp, err := c.api.writeCalendar(ctx, http.MethodPost, "/calendars/"+wire.QuotePath(calID)+"/events", body)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	created := replyOf[googleEvent](resp)
	ref := ""
	if created.ID != "" {
		ref = encodeEventRef(calID, created.ID, calID == "primary")
	}
	return core.CalendarReceipt{WriteReceipt: core.WriteReceipt{Status: resp.Status}, EventRef: ref}, nil
}

func (c *Connector) createMeeting(ctx context.Context, fields core.CalendarFields) (core.CalendarReceipt, error) {
	calID, err := c.resolveCalendar(ctx, textOf(fields.Calendar))
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	body, err := c.buildCreationBody(fields, false)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	attendees := make([]map[string]any, 0, len(fields.Invitees))
	for _, inv := range fields.Invitees {
		addr := strings.ToLower(strings.TrimSpace(inv.Address))
		if addr == "" || !strings.Contains(addr, "@") {
			continue
		}
		attendees = append(attendees, map[string]any{
			"email":    addr,
			"optional": inv.Role == core.InviteeOptional,
		})
	}
	body["attendees"] = attendees

	params := url.Values{"sendUpdates": {"all"}}
	resp, err := c.api.writeCalendar(ctx, http.MethodPost, "/calendars/"+wire.QuotePath(calID)+"/events?"+params.Encode(), body)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	created := replyOf[googleEvent](resp)
	receipt := core.CalendarReceipt{
		WriteReceipt: core.WriteReceipt{Status: resp.Status},
		MeetingLink:  created.HangoutLink,
	}
	if created.ID != "" {
		receipt.EventRef = encodeEventRef(calID, created.ID, calID == "primary")
		if created.Start != nil && created.End != nil {
			cal := googleCalendar{ID: calID, Summary: calID, Primary: calID == "primary"}
			if ev, parseErr := parseEvent(created, cal, c.cachedOwnerAddresses(), zone(c.environment.Config)); parseErr == nil && ev.Start != "" && ev.End != "" {
				receipt.Event = &ev
			}
		}
	}
	return receipt, nil
}

func (c *Connector) modifyEvent(ctx context.Context, eventRef string, fields core.CalendarFields) (core.CalendarReceipt, error) {
	calID, evID := decodeEventRef(eventRef)
	if fields.Calendar != nil && strings.TrimSpace(*fields.Calendar) != "" {
		var err error
		calID, err = c.resolveCalendar(ctx, *fields.Calendar)
		if err != nil {
			return core.CalendarReceipt{}, err
		}
	}
	body, err := c.buildModificationBody(fields)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	resp, err := c.api.writeCalendar(ctx, http.MethodPatch, "/calendars/"+wire.QuotePath(calID)+"/events/"+wire.QuotePath(evID), body)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{WriteReceipt: core.WriteReceipt{Status: resp.Status}, EventRef: eventRef}, nil
}

func (c *Connector) deleteEvent(ctx context.Context, eventRef string) (core.CalendarReceipt, error) {
	calID, evID := decodeEventRef(eventRef)
	resp, err := c.api.writeCalendar(ctx, http.MethodDelete, "/calendars/"+wire.QuotePath(calID)+"/events/"+wire.QuotePath(evID), nil)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{WriteReceipt: core.WriteReceipt{Status: resp.Status}, EventRef: eventRef}, nil
}

func (c *Connector) replyEvent(ctx context.Context, write core.CalendarWrite) (core.CalendarReceipt, error) {
	tr := c.environment.Translator
	googleAnswer, ok := googleAnswerMap[write.Answer]
	if !ok {
		return core.CalendarReceipt{}, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_agenda.unknown_answer_expected", core.StringParam("answer", write.Answer)),
		}
	}
	calID, evID := decodeEventRef(write.EventRef)
	path := "/calendars/" + wire.QuotePath(calID) + "/events/" + wire.QuotePath(evID)
	var existing struct {
		Attendees []map[string]any `json:"attendees"`
	}
	if err := c.api.getCalendar(ctx, path, &existing); err != nil {
		return core.CalendarReceipt{}, err
	}
	attendees, err := c.updatedAttendees(ctx, existing.Attendees, googleAnswer, write.Comment)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	sendUpdates := "none"
	if write.SendAnswer {
		sendUpdates = "all"
	}
	params := url.Values{"sendUpdates": {sendUpdates}}
	resp, err := c.api.writeCalendar(ctx, http.MethodPatch, path+"?"+params.Encode(), map[string]any{"attendees": attendees})
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	return core.CalendarReceipt{WriteReceipt: core.WriteReceipt{Status: resp.Status}, EventRef: write.EventRef}, nil
}

func (c *Connector) updatedAttendees(
	ctx context.Context,
	existing []map[string]any,
	googleAnswer string,
	comment string,
) ([]map[string]any, error) {
	attendees := make([]map[string]any, len(existing))
	for i, item := range existing {
		attendees[i] = cloneMap(item)
	}
	applyAnswer := func(entry map[string]any) {
		entry["responseStatus"] = googleAnswer
		if comment != "" {
			entry["comment"] = comment
		}
	}
	for _, entry := range attendees {
		if self, _ := entry["self"].(bool); self {
			applyAnswer(entry)
			return attendees, nil
		}
	}
	owner, err := c.Owner(ctx)
	if err != nil {
		return nil, err
	}
	for _, entry := range attendees {
		mail := strings.ToLower(strings.TrimSpace(wire.String(entry["email"])))
		if mail != "" && slices.Contains(owner.Addresses, mail) {
			applyAnswer(entry)
			return attendees, nil
		}
	}
	if len(owner.Addresses) == 0 {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.T("msg.gmail_agenda.owner_not_invited"),
		}
	}
	entry := map[string]any{"email": owner.Addresses[0]}
	applyAnswer(entry)
	return append(attendees, entry), nil
}

func (c *Connector) buildCreationBody(fields core.CalendarFields, isBlock bool) (map[string]any, error) {
	tr := c.environment.Translator
	subject := strings.TrimSpace(textOf(fields.Subject))
	startText := strings.TrimSpace(textOf(fields.Start))
	endText := strings.TrimSpace(textOf(fields.End))
	if subject == "" || startText == "" || endText == "" {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: tr.T("msg.gmail_agenda.fields_required"),
		}
	}
	if isBlock {
		subject = core.BlockSubject(subject)
	}
	allDay := isSet(fields.AllDay)
	loc := zone(c.environment.Config)
	startVal, err := googleEventDate(startText, allDay, loc)
	if err != nil {
		return nil, err
	}
	endVal, err := googleEventDate(endText, allDay, loc)
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"summary":      subject,
		"start":        startVal,
		"end":          endVal,
		"transparency": googleTransparency(textOf(fields.ShownAs)),
	}
	if desc := textOf(fields.Body); desc != "" {
		body["description"] = desc
	}
	if locText := textOf(fields.Location); locText != "" {
		body["location"] = locText
	}
	if isSet(fields.Private) {
		body["visibility"] = "private"
	}
	return body, nil
}

func (c *Connector) buildModificationBody(fields core.CalendarFields) (map[string]any, error) {
	body := map[string]any{}
	allDay := isSet(fields.AllDay)
	loc := zone(c.environment.Config)
	if fields.Subject != nil {
		if s := strings.TrimSpace(*fields.Subject); s != "" {
			body["summary"] = s
		}
	}
	if fields.Start != nil {
		v, err := googleEventDate(*fields.Start, allDay, loc)
		if err != nil {
			return nil, err
		}
		body["start"] = v
	}
	if fields.End != nil {
		v, err := googleEventDate(*fields.End, allDay, loc)
		if err != nil {
			return nil, err
		}
		body["end"] = v
	}
	if fields.Body != nil {
		body["description"] = *fields.Body
	}
	if fields.Location != nil {
		body["location"] = *fields.Location
	}
	if fields.ShownAs != nil {
		body["transparency"] = googleTransparency(*fields.ShownAs)
	}
	if isSet(fields.Private) {
		body["visibility"] = "private"
	}
	if len(body) == 0 {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: c.environment.Translator.T("msg.gmail_agenda.nothing_to_modify"),
		}
	}
	return body, nil
}

func googleEventDate(isoUTC string, allDay bool, loc *time.Location) (map[string]string, error) {
	parsed, err := core.ParseUTC(isoUTC)
	if err != nil {
		return nil, &core.ConnectorError{Code: core.CodeExternal, Reason: err.Error()}
	}
	if allDay {
		return map[string]string{"date": core.LocalISO(parsed, loc)[:10]}, nil
	}
	return map[string]string{"dateTime": core.ToUTCISO(parsed), "timeZone": "UTC"}, nil
}

func googleTransparency(shownAs string) string {
	if shownAs == "free" {
		return "transparent"
	}
	return "opaque"
}

func (c *Connector) cachedOwnerAddresses() []string {
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	if c.owner == nil {
		return nil
	}
	return append([]string{}, c.owner.Addresses...)
}

func isInvalidEventRef(ref string) bool {
	calID, evID := decodeEventRef(ref)
	return isInvalidRef(calID) || isInvalidRef(evID)
}

func cloneMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func isSet(flag *bool) bool { return flag != nil && *flag }

func textOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
