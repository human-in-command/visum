// The writes of the calendar (ported from `repondre_evenement`, `creer_evenement`, `creer_reunion`, `modifier_evenement`
// and `supprimer_evenement` of `assistant/connecteurs/m365/connecteur.py`, and from the bodies of `analyse.py`). Each one
// is a single request: Microsoft itself tells the people it concerns.

package m365

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// answerVerbs are the answers to an invitation, as Graph names them.
var answerVerbs = map[string]string{core.CalendarAnswerAccept: "accept", core.CalendarAnswerDecline: "decline",
	core.CalendarAnswerTentative: "tentativelyAccept"}

// inviteeTypes are the roles of an invitee, as Graph names them.
var inviteeTypes = map[string]string{core.InviteeRequired: "required", core.InviteeOptional: "optional"}

var shownAsValues = []string{"free", "tentative", "busy", "oof", "workingElsewhere"}

const defaultShownAs = "busy"

var _ core.ConnectorCalendarWrite = (*Connector)(nil)

// eventBody is what a write sets of an event, under the names of Graph.
type eventBody map[string]any

// WriteCalendar answers an invitation, or creates, changes or deletes an event.
func (c *Connector) WriteCalendar(ctx context.Context, authorization core.WriteAuthorization, write core.CalendarWrite) (core.CalendarReceipt, error) {
	if err := authorization.Permit(core.PreflightActionAgenda, core.WriteCalendarRef(write.EventRef), c.environment.Translator); err != nil {
		return core.CalendarReceipt{}, err
	}
	if err := c.require(core.PartCalendar, core.LevelWrite); err != nil {
		return core.CalendarReceipt{}, err
	}
	creates := write.Operation == core.CalendarCreate || write.Operation == core.CalendarMeeting
	if creates != (write.EventRef == "") || !creates && isBlankID(write.EventRef) {
		return core.CalendarReceipt{}, &core.ConnectorError{Code: core.CodeExternal,
			Reason: "the calendar operation and the event it is about do not fit: nothing was sent"}
	}
	method, address, body, err := c.calendarRequest(write)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	response, err := c.graph.write(ctx, method, address, body)
	if err != nil {
		return core.CalendarReceipt{}, err
	}
	receipt := core.CalendarReceipt{WriteReceipt: core.WriteReceipt{Status: response.Status}, EventRef: write.EventRef}
	if !creates {
		return receipt, nil
	}
	receipt.EventRef = replyOf[graphReference](response).ID
	receipt.MeetingLink = replyOf[struct {
		Meeting struct {
			Link string `json:"joinUrl"`
		} `json:"onlineMeeting"`
	}](response).Meeting.Link
	// The event exists: an answer that does not tell it whole is no failure.
	created := replyOf[graphEvent](response)
	if event, err := created.event(); err == nil && event.Ref != "" && event.Start != "" && event.End != "" {
		receipt.Event = &event
	}
	return receipt, nil
}

// calendarRequest is the request of a write. body is nil when it has none.
func (c *Connector) calendarRequest(write core.CalendarWrite) (method, address string, body any, err error) {
	event := "/me/events/" + escapeID(write.EventRef)
	var content eventBody
	switch write.Operation {
	case core.CalendarReply:
		verb := answerVerbs[write.Answer]
		if verb == "" {
			return "", "", nil, c.refusal("msg.m365_analyse.unknown_response", core.StringParam("response", write.Answer))
		}
		content = eventBody{"sendResponse": write.SendAnswer}
		if comment := strings.TrimSpace(write.Comment); comment != "" {
			if !write.SendAnswer { // Graph refuses the comment of an answer that is not sent
				return "", "", nil, c.refusal("msg.services_agenda.comment_needs_send")
			}
			content["comment"] = comment
		}
		return http.MethodPost, event + "/" + verb, content, nil
	case core.CalendarCreate:
		content, err = c.blockBody(write.Fields)
		return http.MethodPost, "/me/events", content, err
	case core.CalendarMeeting:
		content, err = c.meetingBody(write.Fields)
		return http.MethodPost, "/me/events", content, err
	case core.CalendarModify:
		content, err = c.changeBody(write.Fields)
		return http.MethodPatch, event, content, err
	case core.CalendarDelete:
		return http.MethodDelete, event, nil, nil
	}
	return "", "", nil, c.refusal("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(write.Operation)))
}

// blockBody is a block of time of the owner: its subject is marked, and it invites nobody.
func (c *Connector) blockBody(fields core.CalendarFields) (eventBody, error) {
	allDay := isSet(fields.AllDay)
	body, err := c.newEventBody(fields, allDay, map[string]bool{"agenda": fields.Calendar != nil, "invites": len(fields.Invitees) > 0,
		"teams": isSet(fields.Teams)})
	if err != nil {
		return nil, err
	}
	body["subject"] = core.BlockSubject(textOf(fields.Subject))
	if allDay {
		body["isAllDay"] = true
	}
	if isSet(fields.Private) {
		body["sensitivity"] = "private"
	}
	if text := textOf(fields.Body); text != "" {
		body["body"] = graphBody{ContentType: "text", Content: text}
	}
	return body, nil
}

// meetingBody is a meeting: others see its subject, so it carries no mark, and Microsoft invites each of them.
func (c *Connector) meetingBody(fields core.CalendarFields) (eventBody, error) {
	subject := strings.TrimSpace(textOf(fields.Subject))
	if subject == "" {
		return nil, c.refusal("msg.m365_analyse.meeting_needs_subject")
	}
	if core.IsBlockSubject(subject) {
		return nil, c.refusal("msg.m365_analyse.meeting_subject_marked", core.StringParam("mark", core.BlockSubject("")))
	}
	body, err := c.newEventBody(fields, false, map[string]bool{"agenda": fields.Calendar != nil, "journee": isSet(fields.AllDay), //nolint:misspell // names shared with Python
		"prive": isSet(fields.Private)}) //nolint:misspell // name shared with Python
	if err != nil {
		return nil, err
	}
	attendees := []eventBody{}
	for _, invitee := range fields.Invitees {
		address, kind := strings.ToLower(strings.TrimSpace(invitee.Address)), inviteeTypes[invitee.Role]
		if !strings.Contains(address, "@") || kind == "" {
			return nil, c.refusal("msg.m365_analyse.unreadable_invitee", core.StringParam("invitee", invitee.Address+" ("+invitee.Role+")"))
		}
		attendees = append(attendees, eventBody{"emailAddress": map[string]string{"address": address}, "type": kind})
	}
	if len(attendees) == 0 {
		return nil, c.refusal("msg.m365_analyse.meeting_without_invitee")
	}
	body["subject"], body["attendees"], body["responseRequested"] = subject, attendees, true
	if isSet(fields.Teams) {
		body["isOnlineMeeting"], body["onlineMeetingProvider"] = true, "teamsForBusiness"
	}
	if text := textOf(fields.Body); text != "" { // Graph adds the block to join the meeting under it
		body["body"] = graphBody{ContentType: "html", Content: core.MarkdownHTML(text)}
	}
	return body, nil
}

// newEventBody is what a block and a meeting share. unfit are the fields that this one cannot carry, and whether they
// were given: none is dropped in silence.
func (c *Connector) newEventBody(fields core.CalendarFields, allDay bool, unfit map[string]bool) (eventBody, error) {
	if err := c.refuseFields(unfit); err != nil {
		return nil, err
	}
	body := eventBody{"showAs": defaultShownAs, "isReminderOn": true}
	start, end := textOf(fields.Start), textOf(fields.End)
	if err := c.setTimes(body, &start, &end, allDay); err != nil {
		return nil, err
	}
	if fields.ShownAs != nil {
		if !slices.Contains(shownAsValues, *fields.ShownAs) {
			return nil, c.refusal("msg.m365_analyse.unknown_show_as", core.StringParam("value", *fields.ShownAs),
				core.StringParam("allowed", strings.Join(shownAsValues, "|")))
		}
		body["showAs"] = *fields.ShownAs
	}
	if place := textOf(fields.Location); place != "" {
		body["location"] = map[string]string{"displayName": place}
	}
	return body, nil
}

// changeBody is the fields to change, and no other. The subject is sent as it is given: the mark of a block is in it.
func (c *Connector) changeBody(fields core.CalendarFields) (eventBody, error) {
	if err := c.refuseFields(map[string]bool{"agenda": fields.Calendar != nil, "invites": fields.Invitees != nil,
		"teams": fields.Teams != nil}); err != nil {
		return nil, err
	}
	body, allDay := eventBody{}, isSet(fields.AllDay)
	if fields.Subject != nil {
		subject := strings.TrimSpace(*fields.Subject)
		if subject == "" {
			return nil, c.refusal("msg.m365_analyse.nothing_to_change")
		}
		body["subject"] = subject
	}
	if err := c.setTimes(body, fields.Start, fields.End, allDay); err != nil {
		return nil, err
	}
	if allDay {
		body["isAllDay"] = true
	}
	if isSet(fields.Private) {
		body["sensitivity"] = "private"
	}
	if fields.Body != nil {
		body["body"] = graphBody{ContentType: "text", Content: *fields.Body}
	}
	if fields.Location != nil {
		body["location"] = map[string]string{"displayName": *fields.Location}
	}
	if fields.ShownAs != nil {
		if !slices.Contains(shownAsValues, *fields.ShownAs) {
			return nil, c.refusal("msg.m365_analyse.unknown_show_as_short", core.StringParam("value", *fields.ShownAs))
		}
		body["showAs"] = *fields.ShownAs
	}
	if len(body) == 0 {
		return nil, c.refusal("msg.m365_analyse.nothing_to_change")
	}
	return body, nil
}

func (c *Connector) refuseFields(given map[string]bool) error {
	names := []string{}
	for name, present := range given {
		if present {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	return c.refusal("msg.m365_analyse.fields_not_modifiable", core.StringParam("fields", strings.Join(names, ", ")))
}

// setTimes sets the bounds that are given, and checks their order when both are.
func (c *Connector) setTimes(body eventBody, start, end *string, allDay bool) error {
	var first, last time.Time
	for _, bound := range []struct {
		name string
		text *string
		read *time.Time
	}{{"start", start, &first}, {"end", end, &last}} {
		if bound.text == nil {
			continue
		}
		at, err := core.ParseUTC(*bound.text)
		if err != nil {
			return c.refusal("msg.m365_analyse.unreadable_time", core.StringParam("value", *bound.text))
		}
		*bound.read = at
		if body[bound.name], err = c.eventTime(at, allDay); err != nil {
			return err
		}
	}
	if start != nil && end != nil && !last.After(first) {
		return c.refusal("msg.m365_analyse.end_before_start")
	}
	return nil
}

// eventTime is an instant as Graph takes it: in UTC, or for a whole day, midnight in the zone of the owner, by its name.
func (c *Connector) eventTime(at time.Time, allDay bool) (graphTime, error) {
	const wallTime = "2006-01-02T15:04:05"
	if !allDay {
		return graphTime{DateTime: at.UTC().Format(wallTime), Zone: "UTC"}, nil
	}
	location := zone(c.environment.Config)
	local := core.ToLocal(at, location)
	if local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
		return graphTime{}, c.refusal("msg.m365_analyse.all_day_not_midnight", core.StringParam("time", local.Format("15:04")))
	}
	name := local.Location().String()
	switch name {
	case "Local", "": // the zone of the machine: Go does not tell its name
		return graphTime{}, c.refusal("msg.m365_analyse.all_day_no_timezone")
	case "Etc/UTC":
		name = "UTC"
	}
	for windows, iana := range windowsZones {
		if iana == name {
			name = windows
		}
	}
	return graphTime{DateTime: local.Format(wallTime), Zone: name}, nil
}

func isSet(flag *bool) bool { return flag != nil && *flag }

func textOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
