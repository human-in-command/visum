// Pure Microsoft Graph calendar request preview (ported from `requete_agenda` of
// `assistant/connecteurs/m365/connecteur.py` and `corps_*` of `analyse.py`): builds the HTTP method, path, and
// ordered JSON body for `--dry-run` without touching the network.

package m365

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PreviewCalendarRequest builds the HTTP call that `WriteCalendar` would make, without network I/O.
func PreviewCalendarRequest(write core.CalendarWrite, loc *time.Location, tr *core.Translator) (core.CalendarRequestPreview, error) {
	switch write.Operation {
	case core.CalendarReply:
		return previewReplyRequest(write, tr)
	case core.CalendarCreate:
		body, err := previewBlockBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{Method: http.MethodPost, Path: "/me/events", Body: body}, nil
	case core.CalendarMeeting:
		body, err := previewMeetingBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{Method: http.MethodPost, Path: "/me/events", Body: body}, nil
	case core.CalendarModify:
		body, err := previewModifyBody(write.Fields, loc, tr)
		if err != nil {
			return core.CalendarRequestPreview{}, err
		}
		return core.CalendarRequestPreview{Method: http.MethodPatch, Path: "/me/events/{id}", Body: body}, nil
	case core.CalendarDelete:
		return core.CalendarRequestPreview{Method: http.MethodDelete, Path: "/me/events/{id}", Body: core.NullValue()}, nil
	default:
		return core.CalendarRequestPreview{}, &core.AppError{
			Reason: tr.T("msg.mail.unknown_operation", core.StringParam("operation", core.PythonRepr(write.Operation))),
		}
	}
}

func previewReplyRequest(write core.CalendarWrite, tr *core.Translator) (core.CalendarRequestPreview, error) {
	verb := answerVerbs[write.Answer]
	if verb == "" {
		return core.CalendarRequestPreview{}, &core.AppError{
			Reason: tr.T("msg.m365_analyse.unknown_response", core.StringParam("response", write.Answer)),
		}
	}
	obj := core.NewOrderedObject()
	if comment := strings.TrimSpace(write.Comment); comment != "" {
		if !write.SendAnswer {
			return core.CalendarRequestPreview{}, &core.AppError{Reason: tr.T("msg.services_agenda.comment_needs_send")}
		}
		obj.Set("comment", core.StringValue(comment))
	}
	obj.Set("sendResponse", core.BoolValue(write.SendAnswer))
	return core.CalendarRequestPreview{
		Method: http.MethodPost,
		Path:   "/me/events/{id}/" + verb,
		Body:   core.ObjectValue(obj),
	}, nil
}

func previewBlockBody(fields core.CalendarFields, loc *time.Location, tr *core.Translator) (core.Value, error) {
	allDay := isSet(fields.AllDay)
	start, end, shown, err := checkNewEventFields(fields, tr)
	if err != nil {
		return core.Value{}, err
	}
	startVal, err := previewEventTime(start, allDay, loc, tr)
	if err != nil {
		return core.Value{}, err
	}
	endVal, err := previewEventTime(end, allDay, loc, tr)
	if err != nil {
		return core.Value{}, err
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "subject", Value: core.StringValue(core.BlockSubject(textOf(fields.Subject)))},
		core.Field{Key: "start", Value: startVal},
		core.Field{Key: "end", Value: endVal},
		core.Field{Key: "showAs", Value: core.StringValue(shown)},
		core.Field{Key: "isReminderOn", Value: core.BoolValue(true)},
	)
	if allDay {
		obj.Set("isAllDay", core.BoolValue(true))
	}
	if isSet(fields.Private) {
		obj.Set("sensitivity", core.StringValue("private"))
	}
	if text := textOf(fields.Body); text != "" {
		obj.Set("body", previewGraphBody("text", text))
	}
	if place := textOf(fields.Location); place != "" {
		obj.Set("location", core.ObjectValue(core.NewOrderedObject(core.Field{Key: "displayName", Value: core.StringValue(place)})))
	}
	return core.ObjectValue(obj), nil
}

func previewMeetingBody(fields core.CalendarFields, loc *time.Location, tr *core.Translator) (core.Value, error) {
	subject := strings.TrimSpace(textOf(fields.Subject))
	if subject == "" {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.meeting_needs_subject")}
	}
	if core.IsBlockSubject(subject) {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.meeting_subject_marked",
			core.StringParam("mark", core.BlockSubject("")))}
	}
	start, end, shown, err := checkNewEventFields(fields, tr)
	if err != nil {
		return core.Value{}, err
	}
	attendees, err := previewMeetingAttendees(fields.Invitees, tr)
	if err != nil {
		return core.Value{}, err
	}
	startVal, err := previewEventTime(start, false, loc, tr)
	if err != nil {
		return core.Value{}, err
	}
	endVal, err := previewEventTime(end, false, loc, tr)
	if err != nil {
		return core.Value{}, err
	}
	obj := core.NewOrderedObject(
		core.Field{Key: "subject", Value: core.StringValue(subject)},
		core.Field{Key: "start", Value: startVal},
		core.Field{Key: "end", Value: endVal},
		core.Field{Key: "showAs", Value: core.StringValue(shown)},
		core.Field{Key: "isReminderOn", Value: core.BoolValue(true)},
		core.Field{Key: "responseRequested", Value: core.BoolValue(true)},
		core.Field{Key: "attendees", Value: core.ListValue(attendees)},
	)
	if isSet(fields.Teams) {
		obj.Set("isOnlineMeeting", core.BoolValue(true))
		obj.Set("onlineMeetingProvider", core.StringValue("teamsForBusiness"))
	}
	if text := textOf(fields.Body); text != "" {
		obj.Set("body", previewGraphBody("html", core.MarkdownHTML(text)))
	}
	if place := textOf(fields.Location); place != "" {
		obj.Set("location", core.ObjectValue(core.NewOrderedObject(core.Field{Key: "displayName", Value: core.StringValue(place)})))
	}
	return core.ObjectValue(obj), nil
}

func previewMeetingAttendees(invitees []core.CalendarInvitee, tr *core.Translator) ([]core.Value, error) {
	attendees := make([]core.Value, 0, len(invitees))
	for _, invitee := range invitees {
		address, kind := strings.ToLower(strings.TrimSpace(invitee.Address)), inviteeTypes[invitee.Role]
		if !strings.Contains(address, "@") || kind == "" {
			return nil, &core.AppError{Reason: tr.T("msg.m365_analyse.unreadable_invitee",
				core.StringParam("invitee", invitee.Address+" ("+invitee.Role+")"))}
		}
		attendees = append(attendees, core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "emailAddress", Value: core.ObjectValue(core.NewOrderedObject(
				core.Field{Key: "address", Value: core.StringValue(address)},
			))},
			core.Field{Key: "type", Value: core.StringValue(kind)},
		)))
	}
	if len(attendees) == 0 {
		return nil, &core.AppError{Reason: tr.T("msg.m365_analyse.meeting_without_invitee")}
	}
	return attendees, nil
}

func previewModifyBody(fields core.CalendarFields, loc *time.Location, tr *core.Translator) (core.Value, error) {
	obj, allDay := core.NewOrderedObject(), isSet(fields.AllDay)
	if fields.Subject != nil {
		subject := strings.TrimSpace(*fields.Subject)
		if subject == "" {
			return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.nothing_to_change")}
		}
		obj.Set("subject", core.StringValue(subject))
	}
	first, last, err := previewModifyTimes(&obj, fields.Start, fields.End, allDay, loc, tr)
	if err != nil {
		return core.Value{}, err
	}
	if allDay {
		obj.Set("isAllDay", core.BoolValue(true))
	}
	if isSet(fields.Private) {
		obj.Set("sensitivity", core.StringValue("private"))
	}
	if fields.Body != nil {
		obj.Set("body", previewGraphBody("text", *fields.Body))
	}
	if fields.Location != nil {
		obj.Set("location", core.ObjectValue(core.NewOrderedObject(core.Field{Key: "displayName", Value: core.StringValue(*fields.Location)})))
	}
	if fields.ShownAs != nil {
		if !slices.Contains(shownAsValues, *fields.ShownAs) {
			return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.unknown_show_as_short",
				core.StringParam("value", *fields.ShownAs))}
		}
		obj.Set("showAs", core.StringValue(*fields.ShownAs))
	}
	if len(obj.Fields()) == 0 {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.nothing_to_change")}
	}
	if fields.Start != nil && fields.End != nil && !last.After(first) {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.end_before_start")}
	}
	return core.ObjectValue(obj), nil
}

func previewModifyTimes(obj *core.OrderedObject, start, end *string, allDay bool, loc *time.Location,
	tr *core.Translator) (time.Time, time.Time, error) {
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
			return time.Time{}, time.Time{}, &core.AppError{Reason: tr.T("msg.m365_analyse.unreadable_time",
				core.StringParam("value", *bound.text))}
		}
		*bound.read = at
		val, err := previewEventTime(at, allDay, loc, tr)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		obj.Set(bound.name, val)
	}
	return first, last, nil
}

func checkNewEventFields(fields core.CalendarFields, tr *core.Translator) (time.Time, time.Time, string, error) {
	startText, endText := textOf(fields.Start), textOf(fields.End)
	first, err := core.ParseUTC(startText)
	if err != nil {
		return time.Time{}, time.Time{}, "", &core.AppError{Reason: tr.T("msg.m365_analyse.unreadable_time",
			core.StringParam("value", startText))}
	}
	last, err := core.ParseUTC(endText)
	if err != nil {
		return time.Time{}, time.Time{}, "", &core.AppError{Reason: tr.T("msg.m365_analyse.unreadable_time",
			core.StringParam("value", endText))}
	}
	if !last.After(first) {
		return time.Time{}, time.Time{}, "", &core.AppError{Reason: tr.T("msg.m365_analyse.end_before_start")}
	}
	shown := defaultShownAs
	if fields.ShownAs != nil {
		if !slices.Contains(shownAsValues, *fields.ShownAs) {
			return time.Time{}, time.Time{}, "", &core.AppError{Reason: tr.T("msg.m365_analyse.unknown_show_as",
				core.StringParam("value", *fields.ShownAs), core.StringParam("allowed", strings.Join(shownAsValues, "|")))}
		}
		shown = *fields.ShownAs
	}
	return first, last, shown, nil
}

func previewEventTime(at time.Time, allDay bool, loc *time.Location, tr *core.Translator) (core.Value, error) {
	const wallTime = "2006-01-02T15:04:05"
	if !allDay {
		return core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "dateTime", Value: core.StringValue(at.UTC().Format(wallTime))},
			core.Field{Key: "timeZone", Value: core.StringValue("UTC")},
		)), nil
	}
	local := core.ToLocal(at, loc)
	if local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.all_day_not_midnight",
			core.StringParam("time", local.Format("15:04")))}
	}
	name := ianaZoneName(local.Location())
	if name == "" {
		return core.Value{}, &core.AppError{Reason: tr.T("msg.m365_analyse.all_day_no_timezone")}
	}
	if name == "Etc/UTC" {
		name = "UTC"
	}
	for windows, iana := range windowsZones {
		if iana == name {
			name = windows
		}
	}
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "dateTime", Value: core.StringValue(local.Format(wallTime))},
		core.Field{Key: "timeZone", Value: core.StringValue(name)},
	)), nil
}

func previewGraphBody(contentType, content string) core.Value {
	return core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "contentType", Value: core.StringValue(contentType)},
		core.Field{Key: "content", Value: core.StringValue(content)},
	))
}

// ianaZoneName mirrors Python `temps.nom_fuseau()`: returns an explicit location name or resolves `TZ`/`/etc/localtime`.
func ianaZoneName(loc *time.Location) string {
	if loc != nil {
		if name := loc.String(); name != "" && name != "Local" {
			return name
		}
	}
	tz := strings.TrimPrefix(strings.TrimSpace(os.Getenv("TZ")), ":")
	path := tz
	if path == "" {
		if target, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			path = target
		}
	}
	if _, after, ok := strings.Cut(path, "zoneinfo/"); ok && after != "" {
		return after
	}
	if tz == "UTC" || strings.Contains(tz, "/") {
		return tz
	}
	return ""
}
